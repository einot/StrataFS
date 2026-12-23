package tree

// The systematic tests of P6 and P7 of ADR 0064: of §13 the tests 28 to 30, 32 to 34,
// 37 and 40, as the tables What P6 ran of these tests and What P7 adds to these tests
// say. They call Splice directly, and one judge compares each result with the canonical
// builder, and the fetches with The exact fetches.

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

	// gridTestRun is the longest run of data or zeros in one Edit of the model.
	gridTestRun = 20

	// The files of TestSpliceEveryPattern, in slots. All patterns of gridTestSingles
	// slots get one change. Those of 1 to gridTestInsides slots get a cut inside a slot,
	// those of 2 to gridTestDataPairs slots data in two slots, and those of 2 to
	// gridTestPairs slots two changes of which one is zeros, and a cut with growth.
	gridTestSingles   = 10
	gridTestInsides   = 8
	gridTestDataPairs = 7
	gridTestPairs     = 6

	// gridTestLongest is the largest file of TestSplicePastTheOldEnd, in slots, and
	// gridTestPast is the number of slots after the old end that get a chunk.
	gridTestLongest = 60
	gridTestPast    = 24
)

var (
	// gridTestGrown are the sizes, in slots, to which the files of gridTestSingles slots
	// grow, and gridTestGrownBack those to which a file grows after a cut.
	gridTestGrown     = []int{11, 13, 25}
	gridTestGrownBack = []int{7, 13}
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

// has says whether the block ref is stored.
func (q *gridTestQuick) has(ref block.Ref) bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	_, ok := q.blocks[ref]
	return ok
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
// checks the root, the list with its order and its bytes, and the exact fetches: those
// on the ways and of the old leaf first, and then those of a join, each after the node
// with its entry. Then Check must give nil, with no fetch that Splice did not make.
// With the grid of eights it checks the bounds of test 32. It ends the test at the first
// failure.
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
	goes := k.ways(j.q.ref)
	first := goes.first()
	had := gridTestCounts(went)
	if !gridTestParts(went, first, goes.joins) {
		t.Fatalf("%s: the fetches are\n%v, want, in any order inside a level,\n%v, and then, in any order,\n%v (ADR 0064 §13, The exact "+
			"fetches)\n%s", what, went, first, goes.joins, k.text())
	}
	if ref, early := k.early(went, len(first)); early {
		t.Fatalf("%s: %v is fetched before the node that has its entry (ADR 0064, The test surface, P7)\n%s", what, ref, k.text())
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
		now := make(map[gridTestNodePlace]bool, len(k.after.nodes))
		for _, m := range k.after.nodes {
			now[m.place()] = true
		}
		gone := 0
		for _, m := range before.nodes {
			if m.off < e.Keep && !now[m.place()] {
				gone++
			}
		}
		n := len(e.Chunks)
		mostFresh, mostNodes, mostGone := 9*n+7, 3*n+3, 9*n+13
		if goes.looked {
			mostFresh, mostNodes = 9*n+10, 10*n+13
		}
		if fresh > mostFresh || nodes > mostNodes || gone > mostGone || root.Depth > 3 {
			t.Fatalf("%s: with %d chunks there are %d new nodes, %d fetches of nodes, %d old nodes that go and a depth of %d, want at most %d, %d, "+
				"%d and 3 (ADR 0064 §13, test 32)\n%s", what, n, fresh, nodes, gone, root.Depth, mostFresh, mostNodes, mostGone, k.text())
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

// TestSpliceEveryPattern covers ADR 0064 §13, tests 29, 30, 32, 33, 37 and 40: every
// pattern of data and holes. The constants at the top of this file give the numbers of
// slots.
//   - One change: data in each slot, zeros in each slot that has data, a cut to the start
//     of each slot, and growth without a chunk and with one in the last slot.
//   - A cut to one byte before the end of each slot.
//   - Two changes: data and zeros in every pair of slots, in all four ways.
//   - A cut to the start of each slot and then growth, without a chunk and with one in the
//     last slot.
func TestSpliceEveryPattern(t *testing.T) {
	const slot = 4096
	pool := gridTestNewPool()

	// The chunks of the Edits are other bytes than those of the old file.
	chunk := func(i int) Chunk { return Chunk{Index: uint64(i), Data: pool.full[32+i]} }
	zeros := func(i int) Chunk { return Chunk{Index: uint64(i), Data: pool.zeros} }
	for _, g := range gridTestSmall {
		t.Run(fmt.Sprintf("%+v", g), func(t *testing.T) {
			j := gridTestNewJudge(t, gridTestDataCut(t, slot, g))

			// each runs f for every pattern of n slots.
			each := func(n int, f func(pattern int, judge func(what string, e Edit))) {
				for pattern := range 1 << n {
					old := gridTestPattern(j.c, pool, n, pattern)
					before := j.build(t, old)
					j.q.reset(before)
					f(pattern, func(what string, e Edit) {
						t.Helper()
						j.judge(t, what, old, before, e)
					})
				}
			}
			each(gridTestSingles, func(pattern int, judge func(what string, e Edit)) {
				const size = gridTestSingles * slot
				for i := range gridTestSingles {
					judge("a write", Edit{size, size, []Chunk{chunk(i)}})
					if pattern>>i&1 == 1 {
						judge("zeros over data", Edit{size, size, []Chunk{zeros(i)}})
					}
					if i > 0 {
						judge("a cut to the start of a slot", Edit{uint64(i) * slot, uint64(i) * slot, nil})
					}
				}
				for _, n := range gridTestGrown {
					judge("growth", Edit{size, uint64(n) * slot, nil})
					judge("growth with data in the last slot", Edit{size, uint64(n) * slot, []Chunk{chunk(n - 1)}})
				}
			})
			for n := 1; n <= gridTestInsides; n++ {
				each(n, func(_ int, judge func(what string, e Edit)) {
					for i := range n {
						keep := uint64(i+1)*slot - 1
						judge("a cut to one byte before the end of a slot", Edit{keep, keep, nil})
					}
				})
			}
			for n := 2; n <= max(gridTestDataPairs, gridTestPairs); n++ {
				size := uint64(n) * slot
				each(n, func(_ int, judge func(what string, e Edit)) {
					for b := range n {
						for a := range b {
							if n <= gridTestDataPairs {
								judge("data and data", Edit{size, size, []Chunk{chunk(a), chunk(b)}})
							}
							if n <= gridTestPairs {
								judge("zeros and zeros", Edit{size, size, []Chunk{zeros(a), zeros(b)}})
								judge("zeros and data", Edit{size, size, []Chunk{zeros(a), chunk(b)}})
								judge("data and zeros", Edit{size, size, []Chunk{chunk(a), zeros(b)}})
							}
						}
					}
					if n > gridTestPairs {
						return
					}
					for i := 1; i < n; i++ {
						keep := uint64(i) * slot
						for _, m := range gridTestGrownBack {
							judge("a cut and growth", Edit{keep, uint64(m) * slot, nil})
							judge("a cut and growth with data in the last slot", Edit{keep, uint64(m) * slot, []Chunk{chunk(m - 1)}})
						}
					}
				})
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

	// behind is the number of Edits so far whose last slot before Keep is in a long hole,
	// and that have a chunk after Keep.
	behind int
}

// cut is a Keep above 0 and below the size, which is above 1. In one of 8 it is at most
// 108, and in one of 8 it is anywhere in the file. In the others it is in the last slots,
// so that the file does not shrink away. It is at the start of a slot, one byte before
// the end of one, or anywhere inside one.
func (h *gridTestHistory) cut() uint64 {
	slot, size := h.j.c.slot, h.file.size
	n := int(h.file.slots())
	low := max(0, n-h.most)
	switch h.r.IntN(8) {
	case 0:
		return 1 + h.r.Uint64N(min(InlineSize, size-1))
	case 1:
		low = 0
	}
	keep := uint64(low+h.r.IntN(n-low)) * slot
	switch h.r.IntN(3) {
	case 0:
		keep += slot - 1
	case 1:
		keep += h.r.Uint64N(slot)
	}
	return min(max(keep, 1), size-1)
}

// inHole is a Keep below the size whose last slot is in a long hole: a shortest range of the
// grid that has no data. In one of 4 it is inside the slot, and else at its end. ok is false
// if the file has no such hole before its last slot.
func (h *gridTestHistory) inHole() (keep uint64, ok bool) {
	slot, base := h.j.c.slot, uint64(h.j.c.grid.base)
	data := func(i uint64) bool { return !gridTestZero(h.file.slot(i)) }
	var holes []uint64
	for first := uint64(0); first+base < h.file.slots(); first += base {
		if !slices.ContainsFunc(gridTestFrom(first, first+base), data) {
			holes = append(holes, first)
		}
	}
	if len(holes) == 0 {
		return 0, false
	}
	keep = (holes[h.r.IntN(len(holes))] + 1 + h.r.Uint64N(base)) * slot
	if h.r.IntN(4) == 0 {
		keep -= 1 + h.r.Uint64N(slot-1)
	}
	return keep, true
}

// edit is the next Edit. Keep is 0 in one of 16 steps, and a cut in five of 16. If not,
// it is the size. The file grows in one half of the steps, and in three of four if it is
// small. The new end is at the end of a slot, one byte before it, or anywhere inside the
// slot. There are up to 4 chunks of data, of zeros but for the last byte, and of zeros,
// and in one of 4 steps a run of data or of zeros too.
//
// About half of the cuts are in a long hole, if there is one. The file then nearly always
// grows, and has one or two chunks after Keep and nothing else, but in one half of the cases
// a run of zeros before Keep. The exception is a Keep inside a slot with a new end in the
// same slot: no slot comes after Keep, and the chunks are those of any other step.
func (h *gridTestHistory) edit() Edit {
	slot := h.j.c.slot
	e := Edit{Keep: h.file.size}
	hole := false
	if n := h.r.IntN(16); n == 0 {
		e.Keep = 0
	} else if n < 6 && h.file.size > 1 {
		e.Keep = h.cut()
		if h.r.IntN(2) == 0 {
			if keep, ok := h.inHole(); ok {
				e.Keep, hole = keep, true
			}
		}
	}
	e.Size = e.Keep
	grows := h.r.IntN(4)
	if hole || e.Size == 0 || grows < 2 || grows < 3 && int(e.Keep/slot) < h.limit/4 {
		end := uint64(min(h.limit, int(e.Keep/slot)+1+h.r.IntN(h.most))) * slot
		switch h.r.IntN(3) {
		case 0:
			end--
		case 1:
			end -= 1 + h.r.Uint64N(slot-1)
		}
		e.Size = max(e.Keep, end)
	}

	slots := int((e.Size + slot - 1) / slot)
	kinds := make(map[int]int)
	for range h.r.IntN(5) {
		kinds[h.r.IntN(slots)] = h.r.IntN(3)
	}
	if h.r.IntN(4) == 0 {
		kind, first := h.r.IntN(2), h.r.IntN(slots)
		for i := range min(1+h.r.IntN(gridTestRun), slots-first) {
			kinds[first+i] = kind
		}
	}
	if end := int((e.Keep + slot - 1) / slot); hole && end < slots {
		h.behind++
		clear(kinds)
		for range 1 + h.r.IntN(2) {
			kinds[end+h.r.IntN(slots-end)] = 1 + h.r.IntN(2)
		}
		if h.r.IntN(2) == 0 {
			first := h.r.IntN(end)
			for i := range min(1+h.r.IntN(gridTestRun), end-first) {
				kinds[first+i] = 0
			}
		}
	}
	for _, index := range slices.Sorted(maps.Keys(kinds)) {
		i := uint64(index)
		n := min(slot, e.Size-i*slot)
		p := h.pool.kind(kinds[index], n)
		if p == nil {
			p = h.pool.zeros[:n]
		}
		e.Chunks = append(e.Chunks, Chunk{Index: i, Data: p})
	}
	return e
}

// step does one Edit, stores only the list, and reads the whole file back. Then it
// does the second Edit of test 34 in both forms. If Keep is 0, they are the same.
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

	// again does a second Edit. It gives the same root and no new name. judge has compared
	// the list.
	again := func(form string, e Edit) (*gridTestChecked, []Block) {
		t.Helper()
		second, list := h.j.judge(t, what+", the same again, "+form, h.file, h.tree, e)
		if second.after.root != root {
			t.Fatalf("%s: the same again, %s, gives the root %+v, want %+v (ADR 0064 §13, test 34)\n%s", what, form, second.after.root, root,
				second.text())
		}
		for _, l := range list {
			if !h.j.q.has(l.Ref) {
				t.Fatalf("%s: the list of the same again, %s, has the new name %v, want none (ADR 0064 §13, test 34)\n%s", what, form, l.Ref,
					second.text())
			}
		}
		return second, list
	}
	again("literally", e)
	if e.Keep == 0 {
		return
	}
	e.Keep = e.Size
	second, list2 := again("with the new size as Keep", e)
	for _, l := range list2 {
		if l.Ref.Kind == seal.KindIndirect {
			t.Fatalf("%s: the list of the same again has the node %v, want only chunks (ADR 0064 §13, test 34)\n%s", what, l.Ref, second.text())
		}
	}
}

// gridTestHistories runs histories of steps each, from the empty file. It returns the number
// of Edits with a cut in a long hole and a chunk after it.
func gridTestHistories(t *testing.T, c gridTestCut, pool *gridTestPool, stream uint64, histories, steps, limit, most int) int {
	t.Helper()
	j := gridTestNewJudge(t, c)
	largest, behind := uint64(0), 0
	for i := range histories {
		h := &gridTestHistory{j: j, r: rand.New(rand.NewPCG(gridTestSpliceSeed, stream+uint64(i))), pool: pool, limit: limit, most: most}
		h.file = gridTestOf(c, 0, nil)
		h.tree = j.build(t, h.file)
		j.q.reset(h.tree)
		for step := range steps {
			h.step(t, fmt.Sprintf("seed %d, stream %d, step %d", gridTestSpliceSeed, stream+uint64(i), step))
			largest = max(largest, h.file.slots())
		}
		behind += h.behind
	}
	t.Logf("seed %d: %d results, the largest file had %d slots, and %d Edits had a cut in a long hole and a chunk after it",
		gridTestSpliceSeed, j.cases, largest, behind)
	return behind
}

// TestSpliceModel covers ADR 0064 §13, tests 28, 29, 32 to 34, 37 and 40, with a data
// layout.
func TestSpliceModel(t *testing.T) {
	pool := gridTestNewPool()
	for i, g := range gridTestSmall {
		t.Run(fmt.Sprintf("%+v", g), func(t *testing.T) {
			c := gridTestDataCut(t, 4096, g)
			behind := gridTestHistories(t, c, pool, uint64(1000*(i+1)), gridTestDataHistories, gridTestDataSteps, gridTestDataLimit, 24)
			if behind == 0 {
				t.Errorf("no Edit has a cut in a long hole and a chunk after it, want some (ADR 0064 §6, Collect)")
			}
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
