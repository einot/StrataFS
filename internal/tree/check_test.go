package tree

// Tests of P5 of ADR 0064, Check: of §13 the tests 25 to 27, the rules of §6 from
// The slot at Keep on, and the table of P5 in The test surface. The tests by hand
// run in gridTestCheck, which checks when and where Check calls Fetch and Name.
// The systematic part calls Check directly.

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"strata/internal/block"
	"strata/internal/seal"
)

const (
	// gridTestRandomCases is the number of random edits of TestCheckRandom.
	gridTestRandomCases = 3000

	// gridTestEvery is k: the faults are put into every k-th case of the systematic
	// part.
	gridTestEvery = 5

	// gridTestCheckSeed is the seed of TestCheckRandom.
	gridTestCheckSeed = 64025
)

var (
	gridTestAccept   = gridTestOutcome{end: gridTestReturned}
	gridTestMismatch = gridTestOutcome{end: gridTestReturned, err: ErrMismatch}
)

// gridTestOf is the file of size bytes with these slots. A nil one is a hole.
func gridTestOf(c gridTestCut, size uint64, slots [][]byte) gridTestFile {
	return gridTestFile{size: size, slotLen: c.slot, slot: func(i uint64) []byte { return slots[i] }}
}

// gridTestWith is f with p as slot i.
func gridTestWith(f gridTestFile, i uint64, p []byte) gridTestFile {
	slot := f.slot
	f.slot = func(j uint64) []byte {
		if j == i {
			return p
		}
		return slot(j)
	}
	return f
}

// gridTestEqual says whether two files have the same bytes.
func gridTestEqual(a, b gridTestFile) bool {
	if a.size != b.size {
		return false
	}
	for i := range a.slots() {
		p, q := a.slot(i), b.slot(i)
		if !bytes.Equal(p, q) && (!gridTestZero(p) || !gridTestZero(q)) {
			return false
		}
	}
	return true
}

// gridTestEdited is the file old after e, by ADR 0064 §6: a slot of Chunks has its
// Data, and any other slot has the old bytes below Keep and then zeros.
func gridTestEdited(c gridTestCut, old gridTestFile, e Edit) gridTestFile {
	slots := make([][]byte, (e.Size+c.slot-1)/c.slot)
	for i := range slots {
		first := uint64(i) * c.slot
		if first >= e.Keep {
			break
		}
		p := old.slot(uint64(i))
		if p == nil {
			continue
		}
		n := min(c.slot, e.Size-first)
		kept := min(n, e.Keep-first)
		if kept == n && uint64(len(p)) == n {
			slots[i] = p
			continue
		}
		slots[i] = make([]byte, n)
		copy(slots[i], p[:kept])
	}
	for _, ch := range e.Chunks {
		slots[ch.Index] = ch.Data
	}
	return gridTestOf(c, e.Size, slots)
}

// gridTestGives says whether Chunks has slot i.
func gridTestGives(e Edit, i uint64) bool {
	return slices.ContainsFunc(e.Chunks, func(ch Chunk) bool { return ch.Index == i })
}

// gridTestBuilt is the built slot of ADR 0064 §6, if there is one.
func gridTestBuilt(c gridTestCut, oldSize uint64, e Edit) (slot uint64, ok bool) {
	slot = e.Keep / c.slot
	return slot, e.Keep%c.slot != 0 && !gridTestGives(e, slot) && (e.Keep < oldSize || e.Size > e.Keep)
}

// gridTestList is the shortest right list, by The list of a test in ADR 0064 §13.
// file is the content of next.
func gridTestList(c gridTestCut, old gridTestTree, e Edit, next gridTestTree, file gridTestFile) []Block {
	// An inline file has no blocks, so none of these is found below then.
	need := make(map[block.Ref]bool)
	for _, ch := range e.Chunks {
		if !gridTestZero(ch.Data) {
			need[gridTestRef(c.leaf, ch.Data)] = true
		}
	}
	if slot, ok := gridTestBuilt(c, old.root.Size, e); ok {
		if p := file.slot(slot); !gridTestZero(p) {
			need[gridTestRef(c.leaf, p)] = true
		}
	}

	type place struct {
		level     int
		off, span uint64
		ref       block.Ref
		shape     Shape
	}
	had := make(map[place]bool)
	for _, m := range old.nodes {
		if m.off < e.Keep {
			had[place{m.level, m.off, m.span, m.ref, m.shape}] = true
		}
	}
	for _, m := range next.nodes {
		if !had[place{m.level, m.off, m.span, m.ref, m.shape}] {
			need[m.ref] = true
		}
	}

	var list []Block
	for _, s := range next.blocks {
		if need[s.ref] {
			list = append(list, Block{Ref: s.ref, Plaintext: s.plaintext})
		}
	}
	return list
}

// gridTestWhole is the list with all blocks of the new tree.
func gridTestWhole(next gridTestTree) []Block {
	var list []Block
	for _, s := range next.blocks {
		list = append(list, Block{Ref: s.ref, Plaintext: s.plaintext})
	}
	return list
}

// gridTestWithout is a copy of list without the block ref.
func gridTestWithout(t *testing.T, list []Block, ref block.Ref) []Block {
	t.Helper()
	var rest []Block
	for _, b := range list {
		if b.Ref != ref {
			rest = append(rest, b)
		}
	}
	if len(rest) != len(list)-1 {
		t.Fatalf("the list has the block %v %d times, want once (ADR 0064 §13, The list of a test)", ref, len(list)-len(rest))
	}
	return rest
}

// gridTestChecked is a save: the old file, the Edit, and the right result.
type gridTestChecked struct {
	cut    gridTestCut
	old    gridTestFile
	before gridTestTree

	// root is that of before, unless the test gives another old root to Check.
	root Root
	e    Edit

	file  gridTestFile
	after gridTestTree
	list  []Block

	// blocks holds only the old nodes that begin before Keep, and the old leaf of
	// a built slot.
	blocks *gridTestBlocks
	trees  *Trees
}

func gridTestEdit(t *testing.T, c gridTestCut, old gridTestFile, e Edit) *gridTestChecked {
	t.Helper()
	return gridTestEditOf(t, c, old, gridTestBuild(t, c, gridTestNewBlocks(t), old), e)
}

// gridTestEditOf is gridTestEdit for an old tree that was built before.
func gridTestEditOf(t *testing.T, c gridTestCut, old gridTestFile, before gridTestTree, e Edit) *gridTestChecked {
	t.Helper()
	k := &gridTestChecked{cut: c, old: old, before: before, root: before.root, e: e, blocks: gridTestNewBlocks(t)}
	k.file = gridTestEdited(c, old, e)
	k.after = gridTestBuild(t, c, k.blocks, k.file)
	k.list = gridTestList(c, before, e, k.after, k.file)
	k.trees = gridTestTrees(t, c, k.blocks)
	for _, m := range before.nodes {
		if m.off < e.Keep {
			k.blocks.put(m.ref, m.plaintext)
		}
	}
	if slot, ok := gridTestBuilt(c, old.size, e); ok && (!c.inline || old.size > InlineSize) {
		if p := old.slot(slot); !gridTestZero(p) {
			k.blocks.add(c.leaf, p)
		}
	}
	return k
}

// refs are the Refs of these nodes of the old tree, and then of the leaves of
// these old slots.
func (k *gridTestChecked) refs(nodes []int, leaves ...uint64) []block.Ref {
	var refs []block.Ref
	for _, place := range nodes {
		refs = append(refs, k.before.nodes[place].ref)
	}
	for _, slot := range leaves {
		refs = append(refs, gridTestRef(k.cut.leaf, k.old.slot(slot)))
	}
	return refs
}

// gridTestCheck calls Check in a new goroutine. It checks what the table of P5
// says of every call: Fetch and Name run in the caller's goroutine, and no
// goroutine is started; Fetch gets the caller's ctx itself; only old blocks of
// the fake are fetched, unless lacks is set; a leaf is only the last fetch; and
// the arguments are not changed.
func gridTestCheck(t *testing.T, ctx context.Context, b *gridTestBlocks, trees *Trees, old Root, e Edit, next Root,
	blocks []Block) gridTestOutcome {
	t.Helper()
	chunks := slices.Clone(e.Chunks)
	for i := range chunks {
		chunks[i].Data = slices.Clone(chunks[i].Data)
	}
	list := slices.Clone(blocks)
	for i := range list {
		list[i].Plaintext = slices.Clone(list[i].Plaintext)
	}

	b.clear()
	b.setCheck(true)
	defer b.setCheck(false)
	before := runtime.NumGoroutine()
	inProgress := 0
	done := make(chan gridTestOutcome, 1)
	go func() {
		o := gridTestOutcome{end: gridTestExited}
		defer func() {
			inProgress = b.inProgress()
			if o.end != gridTestReturned {
				if v := recover(); v != nil {
					o.end, o.value = gridTestPanicked, v
				}
			}
			done <- o
		}()
		b.setCaller(gridTestGoroutine())
		o.err = trees.Check(ctx, old, e, next, blocks)
		o.end = gridTestReturned
	}()

	var o gridTestOutcome
	select {
	case o = <-done:
	case <-time.After(2 * gridTestPatience):
		t.Fatalf("Check has not ended after %v (ADR 0064 §6)", 2*gridTestPatience)
	}
	if inProgress != 0 {
		t.Errorf("when Check ended, %d fetches were in progress, want 0 (ADR 0064 §6)", inProgress)
	}
	gridTestSettle(t, "Check", before)

	caller := b.callerIs()
	namers, running := b.calls()
	if running > before+1 {
		t.Errorf("during Check there were %d goroutines, want at most %d: it starts none (ADR 0064 §6, The test surface, P5)", running,
			before+1)
	}
	for _, g := range namers {
		if g != caller {
			t.Errorf("Check calls Name in goroutine %d, want the caller's, %d (ADR 0064 §6, The test surface, P5)", g, caller)
		}
	}
	log := b.fetches()
	for i, f := range log {
		if f.goroutine != caller {
			t.Errorf("Check fetches %v in goroutine %d, want the caller's, %d (ADR 0064 §6, The test surface, P5)", f.ref, f.goroutine,
				caller)
		}
		if f.ctx != ctx {
			t.Errorf("Check fetches %v with another ctx than the caller's (ADR 0064 §6, The test surface, P5)", f.ref)
		}
		if !b.lacks && !b.has(f.ref) {
			t.Errorf("Check fetches %v, which is no old block that it may need (ADR 0064 §6, §13 test 27)", f.ref)
		}
		if f.leaf() && i != len(log)-1 {
			t.Errorf("Check fetches the leaf %v as fetch %d of %d, want a leaf only as the last one (ADR 0064 §6)", f.ref, i+1, len(log))
		}
	}

	sameChunk := func(a, b Chunk) bool { return a.Index == b.Index && bytes.Equal(a.Data, b.Data) }
	if !slices.EqualFunc(chunks, e.Chunks, sameChunk) {
		t.Errorf("Check changed the Chunks of the Edit (ADR 0064 §6, The test surface, P5)")
	}
	sameBlock := func(a, b Block) bool { return a.Ref == b.Ref && bytes.Equal(a.Plaintext, b.Plaintext) }
	if !slices.EqualFunc(list, blocks, sameBlock) {
		t.Errorf("Check changed the list of blocks (ADR 0064 §6, The test surface, P5)")
	}
	return o
}

// gridTestInOrder checks that exactly these blocks were fetched, in this order.
func gridTestInOrder(t *testing.T, what string, b *gridTestBlocks, want []block.Ref) {
	t.Helper()
	var got []block.Ref
	for _, f := range b.fetches() {
		got = append(got, f.ref)
	}
	if !slices.Equal(got, want) {
		t.Errorf("%s: the fetches are\n%v, want\n%v (ADR 0064 §6, §13 tests 25 to 27)", what, got, want)
	}
}

// check runs Check on k with this new root and list, and compares the outcome and
// the fetches.
func (k *gridTestChecked) check(t *testing.T, what string, ctx context.Context, next Root, list []Block, want gridTestOutcome,
	fetches []block.Ref) {
	t.Helper()
	o := gridTestCheck(t, ctx, k.blocks, k.trees, k.root, k.e, next, list)
	if o != want {
		t.Errorf("%s: Check %s with the error %v and the value %v, want: %s, %v, %v (ADR 0064 §6, §12, §13 tests 25 to 27)", what, o.end,
			o.err, o.value, want.end, want.err, want.value)
	}
	gridTestInOrder(t, what, k.blocks, fetches)
}

// accepts checks that the right result gives nil with these fetches, for the
// shortest list and for all blocks of the new tree.
func (k *gridTestChecked) accepts(t *testing.T, what string, fetches []block.Ref) {
	t.Helper()
	k.check(t, what+", the shortest list", context.Background(), k.after.root, k.list, gridTestAccept, fetches)
	k.check(t, what+", all blocks", context.Background(), k.after.root, gridTestWhole(k.after), gridTestAccept, fetches)
}

// refuses checks that a faulty result gives ErrMismatch with these fetches.
func (k *gridTestChecked) refuses(t *testing.T, what string, next Root, list []Block, fetches []block.Ref) {
	t.Helper()
	k.check(t, what, context.Background(), next, list, gridTestMismatch, fetches)
}

// refusesFile checks that the tree of another file gives ErrMismatch with these
// fetches, for its shortest list and for all its blocks.
func (k *gridTestChecked) refusesFile(t *testing.T, what string, f gridTestFile, fetches []block.Ref) {
	t.Helper()
	tr := gridTestBuild(t, k.cut, gridTestNewBlocks(t), f)
	k.refuses(t, what+", the shortest list", tr.root, gridTestList(k.cut, k.before, k.e, tr, f), fetches)
	k.refuses(t, what+", all blocks", tr.root, gridTestWhole(tr), fetches)
}

// fails checks that Check returns the error of its last fetch, a *block.Error,
// as it is.
func (k *gridTestChecked) fails(t *testing.T, what string, fetches []block.Ref) {
	t.Helper()
	o := gridTestCheck(t, context.Background(), k.blocks, k.trees, k.root, k.e, k.after.root, k.list)
	gridTestInOrder(t, what, k.blocks, fetches)
	log := k.blocks.fetches()
	if len(log) == 0 {
		return
	}
	want := log[len(log)-1].err
	if _, ok := want.(*block.Error); !ok || o != (gridTestOutcome{end: gridTestReturned, err: want}) {
		t.Errorf("%s: Check %s with %v, want the *block.Error of the last fetch itself, %v (ADR 0064 §12, §13 test 27)", what, o.end, o.err,
			want)
	}
}

// malformed checks that Check returns a *MalformedError with ref and rule.
func (k *gridTestChecked) malformed(t *testing.T, what string, ref block.Ref, rule Rule, fetches []block.Ref) {
	t.Helper()
	o := gridTestCheck(t, context.Background(), k.blocks, k.trees, k.root, k.e, k.after.root, k.list)
	gridTestWantMalformed(t, what, o.err, ref, rule)
	gridTestInOrder(t, what, k.blocks, fetches)
}

// retop makes a new top node from the entries of the right one after edit. It
// returns the root of that tree, and the shortest list with that node.
func (k *gridTestChecked) retop(t *testing.T, edit func(entries []Entry)) (Root, []Block) {
	t.Helper()
	m := k.after.nodes[0]
	entries := slices.Clone(m.entries)
	edit(entries)
	b := gridTestNewBlocks(t)
	top := gridTestNode(t, k.cut.grid, b, m.level, entries...)
	ref := gridTestNodeRef(top)
	return gridTestRoot(m.level, top), append(gridTestWithout(t, k.list, m.ref), Block{Ref: ref, Plaintext: b.blocks[ref]})
}

// hand makes a tree by hand, of one node of level 0 with these entries. It returns
// the root of that tree, and the leaves of the shortest list with that node.
func (k *gridTestChecked) hand(t *testing.T, entries ...Entry) (Root, []Block) {
	t.Helper()
	b := gridTestNewBlocks(t)
	top := gridTestNode(t, k.cut.grid, b, 0, entries...)
	var list []Block
	for _, l := range k.list {
		if l.Ref.Kind != seal.KindIndirect {
			list = append(list, l)
		}
	}
	ref := gridTestNodeRef(top)
	return gridTestRoot(0, top), append(list, Block{Ref: ref, Plaintext: b.blocks[ref]})
}

// gridTestNamed is the entry of a leaf with the bytes p, and with this span.
func gridTestNamed(c gridTestCut, p []byte, span uint64) Entry {
	return Entry{Name: gridTestRef(c.leaf, p).Name, Span: span}
}

// gridTestNew are chunks of new data for these slots of a file of size bytes.
func gridTestNew(c gridTestCut, size uint64, slots ...uint64) []Chunk {
	var chunks []Chunk
	for _, i := range slots {
		chunks = append(chunks, Chunk{Index: i, Data: gridTestBytes(100+i, int(min(c.slot, size-i*c.slot)))})
	}
	return chunks
}

// gridTestZeros are chunks of zeros for these slots of a file of size bytes.
func gridTestZeros(c gridTestCut, size uint64, slots ...uint64) []Chunk {
	var chunks []Chunk
	for _, i := range slots {
		chunks = append(chunks, Chunk{Index: i, Data: make([]byte, min(c.slot, size-i*c.slot))})
	}
	return chunks
}

// gridTestSaves are the files that many tests change.
type gridTestSaves struct {
	c        gridTestCut
	d12, e12 gridTestFile
	f6       gridTestFile

	// short has 2 slots and 100 bytes of data.
	short gridTestFile
}

func gridTestFiles(t *testing.T) gridTestSaves {
	t.Helper()
	const slot = 4096
	c := gridTestDataCut(t, slot, gridTestSmall[0])
	return gridTestSaves{
		c:     c,
		d12:   gridTestSlots(c, 12*slot, gridTestFrom(0, 12)...),
		e12:   gridTestSlots(c, 12*slot, 0, 1, 2, 11),
		f6:    gridTestSlots(c, 6*slot, gridTestFrom(0, 6)...),
		short: gridTestSlots(c, 2*slot+100, 0, 1, 2),
	}
}

// write0 is D12 with a write of new bytes to slot 0. The places of the new nodes
// are those of the old ones.
func (f gridTestSaves) write0(t *testing.T) *gridTestChecked {
	t.Helper()
	k := gridTestEdit(t, f.c, f.d12, Edit{Keep: f.d12.size, Size: f.d12.size, Chunks: gridTestNew(f.c, f.d12.size, 0)})
	if len(k.before.nodes) != 7 || len(k.after.nodes) != 7 || len(k.list) != 4 {
		t.Fatalf("D12 with a write to slot 0 has %d old nodes, %d new ones and a list of %d, want 7, 7 and 4 (ADR 0064 §13)",
			len(k.before.nodes), len(k.after.nodes), len(k.list))
	}
	return k
}

// grow is short after growth to 6 slots, so slot 2 is a built slot.
func (f gridTestSaves) grow(t *testing.T) *gridTestChecked {
	t.Helper()
	return gridTestEdit(t, f.c, f.short, Edit{Keep: f.short.size, Size: 6 * f.c.slot})
}

// TestCheckList covers ADR 0064 §13, The list of a test: what the shortest list
// of a few cases has.
func TestCheckList(t *testing.T) {
	const slot = 4096
	f := gridTestFiles(t)
	for _, tc := range []struct {
		name          string
		old           gridTestFile
		e             Edit
		leaves, nodes int
	}{
		{"D12, its old bytes in slot 0", f.d12, Edit{12 * slot, 12 * slot, []Chunk{{0, f.d12.slot(0)}}}, 1, 0},
		{"D12, new bytes in slot 0", f.d12, Edit{12 * slot, 12 * slot, gridTestNew(f.c, 12*slot, 0)}, 1, 3},
		{"D12, a cut to 3 slots", f.d12, Edit{3 * slot, 3 * slot, nil}, 0, 0},
		{"F6, a cut to 3 slots and the old bytes again", f.f6,
			Edit{3 * slot, 6 * slot, []Chunk{{3, f.f6.slot(3)}, {4, f.f6.slot(4)}, {5, f.f6.slot(5)}}}, 3, 1},
		{"2 slots and 100 bytes grow", f.short, Edit{2*slot + 100, 6 * slot, nil}, 1, 2},
		{"F6, a cut to 100 bytes", f.f6, Edit{100, 100, nil}, 0, 0},
	} {
		k := gridTestEdit(t, f.c, tc.old, tc.e)
		leaves, nodes := 0, 0
		for _, b := range k.list {
			if b.Ref.Kind == seal.KindIndirect {
				nodes++
			} else {
				leaves++
			}
		}
		if leaves != tc.leaves || nodes != tc.nodes {
			t.Errorf("%s: the shortest list has %d leaves and %d nodes, want %d and %d (ADR 0064 §13, The list of a test)", tc.name, leaves,
				nodes, tc.leaves, tc.nodes)
		}
	}
}

// TestCheckAccepts covers ADR 0064 §6 and §13, tests 25 and 27: correct results
// give nil with exactly these fetches, in this order.
func TestCheckAccepts(t *testing.T) {
	const slot = 4096
	f := gridTestFiles(t)
	c, d12, e12, f6 := f.c, f.d12, f.e12, f.f6
	wide := gridTestDataCut(t, 8192, gridTestSmall[0])
	inode := gridTestInodeCut(gridTestSmall[0])
	const inodeSize = 4*65536 + 100

	zeros := slices.Clone(f6.slot(3))
	clear(zeros[:1000])
	inline := gridTestSlots(c, 100, 0)
	one := gridTestSlots(c, slot, 0)
	chunk := gridTestSlots(wide, 5000, 0)
	hole := gridTestSlots(c, 2*slot+100)
	tail := gridTestSlots(c, 2*slot+100, 0)

	for _, tc := range []struct {
		name   string
		cut    gridTestCut
		old    gridTestFile
		e      Edit
		nodes  []int
		leaves []uint64
	}{
		{"F6, a cut to 3 slots and the old bytes again", c, f6,
			Edit{3 * slot, 6 * slot, []Chunk{{3, f6.slot(3)}, {4, f6.slot(4)}, {5, f6.slot(5)}}}, []int{0}, nil},
		{"D12, new bytes in slot 0", c, d12, Edit{12 * slot, 12 * slot, gridTestNew(c, 12*slot, 0)}, []int{0, 1, 3}, nil},
		{"D12, its old bytes in slot 0", c, d12, Edit{12 * slot, 12 * slot, []Chunk{{0, d12.slot(0)}}}, []int{0, 1, 3}, nil},
		{"D12, zeros in slots 3 to 10", c, d12, Edit{12 * slot, 12 * slot, gridTestZeros(c, 12*slot, gridTestFrom(3, 11)...)},
			[]int{0, 1, 4, 2, 5, 6}, nil},
		{"E12, data in slots 3 to 10", c, e12, Edit{12 * slot, 12 * slot, gridTestNew(c, 12*slot, gridTestFrom(3, 11)...)},
			[]int{0, 2}, nil},
		{"E12, data in slot 4", c, e12, Edit{12 * slot, 12 * slot, gridTestNew(c, 12*slot, 4)}, []int{0}, nil},
		{"D12, a cut to 3 slots", c, d12, Edit{3 * slot, 3 * slot, nil}, []int{0, 1, 3}, nil},
		{"D12, a cut to 3 slots and growth", c, d12, Edit{3 * slot, 12 * slot, nil}, []int{0, 1}, nil},
		{"3 slots grow", c, gridTestSlots(c, 3*slot, 0, 1, 2), Edit{3 * slot, 6 * slot, nil}, []int{0}, nil},
		{"2 slots and 100 bytes grow", c, f.short, Edit{2*slot + 100, 6 * slot, nil}, []int{0}, []uint64{2}},
		{"F6, a cut in the zeros of slot 3", c, gridTestWith(f6, 3, zeros), Edit{3*slot + 1000, 3*slot + 1000, nil}, []int{0, 2},
			[]uint64{3}},
		{"F6, a cut to 100 bytes", c, f6, Edit{100, 100, nil}, []int{0, 1}, []uint64{0}},
		{"F6, a cut to 50 bytes and growth to 100", c, f6, Edit{50, 100, nil}, []int{0, 1}, []uint64{0}},
		{"an inline file grows", c, inline, Edit{100, 2*slot + 10, nil}, nil, nil},
		{"an inline file of zeros grows", c, gridTestSlots(c, 100), Edit{100, 2*slot + 10, nil}, nil, nil},
		{"an inline file is cut and grows", c, inline, Edit{50, 120, nil}, nil, nil},
		{"new bytes in an inline file", c, inline, Edit{100, 100, gridTestNew(c, 100, 0)}, nil, nil},
		{"new bytes in the only chunk", c, one, Edit{slot, slot, gridTestNew(c, slot, 0)}, nil, nil},
		{"zeros in the only chunk", c, one, Edit{slot, slot, gridTestZeros(c, slot, 0)}, nil, nil},
		{"a short chunk is cut", wide, chunk, Edit{3000, 3000, nil}, nil, []uint64{0}},
		{"a short chunk grows", wide, chunk, Edit{5000, 3 * 8192, nil}, nil, []uint64{0}},
		{"data in a hole", c, gridTestSlots(c, 2*slot), Edit{2 * slot, 2 * slot, gridTestNew(c, 2*slot, 1)}, nil, nil},
		{"a hole with a short end grows", c, hole, Edit{2*slot + 100, 6 * slot, nil}, nil, nil},
		{"a hole is cut to 50 bytes and grows", c, hole, Edit{50, 6 * slot, nil}, nil, nil},
		{"a hole is cut in slot 1 and grows, with data in slot 4", c, hole, Edit{slot + 50, 6 * slot, gridTestNew(c, 6*slot, 4)}, nil,
			nil},
		{"a file that ends in a hole grows", c, tail, Edit{2*slot + 100, 6 * slot, nil}, []int{0}, nil},
		{"a file that ends in a hole grows, with data in slot 2", c, tail, Edit{2*slot + 100, 6 * slot, gridTestNew(c, 6*slot, 2)},
			[]int{0}, nil},
		{"the inode file, new bytes in block 0", inode, gridTestSlots(inode, inodeSize, 0, 3),
			Edit{inodeSize, inodeSize, gridTestNew(inode, inodeSize, 0)}, []int{0, 1}, nil},
		{"D12, Keep 0", c, d12, Edit{0, 5*slot + 10, gridTestNew(c, 5*slot+10, 0, 5)}, nil, nil},
	} {
		k := gridTestEdit(t, tc.cut, tc.old, tc.e)
		k.accepts(t, tc.name, k.refs(tc.nodes, tc.leaves...))
	}

	// With Keep 0 the old root is not looked at.
	k := gridTestEdit(t, c, d12, Edit{0, 5*slot + 10, gridTestNew(c, 5*slot+10, 0, 5)})
	k.root = Root{Size: 8192, Used: 8192, Name: seal.Name{1}}
	k.accepts(t, "a malformed old root, Keep 0", nil)
}

// TestCheckAcceptsAnotherShape covers ADR 0064 §13, test 25: the same leaves
// under other nodes. The tree of the new file is built on the grid of threes.
func TestCheckAcceptsAnotherShape(t *testing.T) {
	f := gridTestFiles(t)
	eights := gridTestDataCut(t, 4096, gridTestSmall[2])
	k := gridTestEdit(t, eights, f.d12, Edit{f.d12.size, f.d12.size, gridTestNew(eights, f.d12.size, 0)})
	other := gridTestBuild(t, f.c, gridTestNewBlocks(t), k.file)
	if len(k.before.nodes) != 3 || len(other.nodes) != 7 {
		t.Fatalf("the trees have %d and %d nodes, want 3 and 7 (ADR 0064 §2)", len(k.before.nodes), len(other.nodes))
	}
	k.check(t, "another sound shape", context.Background(), other.root, gridTestWhole(other), gridTestAccept, k.refs([]int{0, 1, 2}))
}

// TestCheckNoChange covers ADR 0064 §6 and §13, tests 25 and 26: an Edit that
// changes nothing gives nil for the old root alone. Nothing is fetched, and the
// list is not looked at.
func TestCheckNoChange(t *testing.T) {
	const slot = 4096
	ctx := context.Background()
	f := gridTestFiles(t)
	junk := Block{Ref: gridTestRef(seal.KindData, []byte("junk")), Plaintext: []byte("junk")}
	for _, tc := range []struct {
		name string
		old  gridTestFile
	}{
		{"D12", f.d12},
		{"a chunk", gridTestSlots(f.c, slot, 0)},
		{"a hole", gridTestSlots(f.c, 2*slot)},
		{"an inline file", gridTestSlots(f.c, 100, 0)},
	} {
		k := gridTestEdit(t, f.c, tc.old, Edit{Keep: tc.old.size, Size: tc.old.size})
		for name, list := range map[string][]Block{"no blocks": nil, "a repeated Ref": {junk, junk}} {
			k.check(t, tc.name+", no change, "+name, ctx, k.root, list, gridTestAccept, nil)
		}
	}

	eights := gridTestDataCut(t, slot, gridTestSmall[2])
	k := gridTestEdit(t, eights, f.d12, Edit{Keep: f.d12.size, Size: f.d12.size})
	other := gridTestBuild(t, f.c, gridTestNewBlocks(t), f.d12)
	k.refuses(t, "another shape for no change", other.root, gridTestWhole(other), nil)
}

// TestCheckIgnoresWhatItDoesNotReach covers ADR 0064 §6: a block of the list that
// no node of the new tree names is not judged.
func TestCheckIgnoresWhatItDoesNotReach(t *testing.T) {
	k := gridTestFiles(t).write0(t)
	for _, kind := range []seal.Kind{seal.KindIndirect, seal.KindData} {
		junk := Block{Ref: block.Ref{Kind: kind, Name: seal.Name{1}}, Plaintext: []byte("junk")}
		list := append(slices.Clone(k.list), junk)
		k.check(t, fmt.Sprintf("a block of kind %v that is not reached", kind), context.Background(), k.after.root, list, gridTestAccept,
			k.refs([]int{0, 1, 3}))
	}
}

// TestCheckWrongLeaves covers ADR 0064 §13, test 26: a change that is left out,
// and leaves at wrong places.
func TestCheckWrongLeaves(t *testing.T) {
	const slot = 4096
	f := gridTestFiles(t)
	k := f.write0(t)
	k.refuses(t, "the new root is the old root", k.root, k.list, k.refs([]int{0, 1, 3}))
	swapped := gridTestWith(gridTestWith(k.file, 3, k.file.slot(4)), 4, k.file.slot(3))
	k.refusesFile(t, "slots 3 and 4 have changed places", swapped, k.refs([]int{0, 1, 3, 4}))
	k.refusesFile(t, "slot 5 has another leaf", gridTestWith(k.file, 5, gridTestBytes(200, slot)), k.refs([]int{0, 1, 3, 4}))

	k = gridTestEdit(t, f.c, f.d12, Edit{12 * slot, 12 * slot, gridTestNew(f.c, 12*slot, 0, 1)})
	swapped = gridTestWith(gridTestWith(k.file, 0, k.file.slot(1)), 1, k.file.slot(0))
	k.refusesFile(t, "the new leaves of slots 0 and 1 are exchanged", swapped, k.refs([]int{0, 1, 3}))

	// What was cut comes back.
	k = gridTestEdit(t, f.c, f.d12, Edit{3 * slot, 12 * slot, nil})
	back := gridTestBuild(t, f.c, gridTestNewBlocks(t), gridTestWith(k.file, 3, f.d12.slot(3)))
	k.refuses(t, "slot 3 still has its old leaf after a cut", back.root, gridTestWhole(back), k.refs([]int{0, 1}))
	k.refuses(t, "the old root after a cut and growth", k.root, k.list, k.refs([]int{0, 1}))
}

// TestCheckMissingBlocks covers ADR 0064 §6 and §13, test 26: a block that is
// missing from the list. A node that is not in the list is never fetched.
func TestCheckMissingBlocks(t *testing.T) {
	const slot = 4096
	f := gridTestFiles(t)
	k := f.write0(t)
	leaf := gridTestRef(seal.KindData, k.file.slot(0))
	for _, tc := range []struct {
		name  string
		ref   block.Ref
		nodes []int
	}{
		{"the new top node", k.after.nodes[0].ref, nil},
		{"the new A", k.after.nodes[1].ref, []int{0}},
		{"the new a0", k.after.nodes[3].ref, []int{0, 1}},
		{"the leaf of slot 0", leaf, []int{0, 1, 3}},
	} {
		k.refuses(t, tc.name+" is not in the list", k.after.root, gridTestWithout(t, k.list, tc.ref), k.refs(tc.nodes))
	}

	k = gridTestEdit(t, f.c, f.f6,
		Edit{3 * slot, 6 * slot, []Chunk{{3, f.f6.slot(3)}, {4, f.f6.slot(4)}, {5, f.f6.slot(5)}}})
	if k.after.root != k.root {
		t.Fatalf("the new root of F6 is %+v, want the old one, %+v (ADR 0064 §13, The named case of test 25)", k.after.root, k.root)
	}
	k.refuses(t, "F6, the second node is not in the list", k.root, gridTestWithout(t, k.list, k.before.nodes[2].ref), k.refs([]int{0}))
}

// TestCheckWrongRoot covers ADR 0064 §6 and §13, test 26: a new root with one
// wrong field.
func TestCheckWrongRoot(t *testing.T) {
	const slot = 4096
	k := gridTestFiles(t).write0(t)
	for _, tc := range []struct {
		name  string
		edit  func(r *Root)
		nodes []int
	}{
		{"Used is one slot less", func(r *Root) { r.Used -= slot }, nil},
		{"Size is one less", func(r *Root) { r.Size-- }, nil},
		{"Size is one more", func(r *Root) { r.Size++ }, nil},

		// The old top node is then of a higher level than the new one, so it is opened
		// first (§6, How it compares).
		{"Depth is 2", func(r *Root) { r.Depth = 2 }, []int{0}},
		{"Depth is 4", func(r *Root) { r.Depth = 4 }, nil},
		{"another Name", func(r *Root) { r.Name = seal.Name{1} }, nil},
	} {
		next := k.after.root
		tc.edit(&next)
		k.refuses(t, tc.name, next, k.list, k.refs(tc.nodes))
	}
}

// TestCheckFalseEntries covers ADR 0064 §6, points 8 and 9, and §13, test 26: an
// entry that does not describe its child. The names above it are right.
func TestCheckFalseEntries(t *testing.T) {
	const slot = 4096
	f := gridTestFiles(t)
	for _, tc := range []struct {
		name  string
		edit  func(entries []Entry)
		used  uint64
		nodes []int
	}{
		// B is old. It is not in the list, and is never fetched.
		{"a false used of B", func(e []Entry) { e[1].Child.Used = 5 * slot }, 11 * slot, []int{0, 1, 3}},
		{"a false count of B", func(e []Entry) { e[1].Child.Entries = 3 }, 12 * slot, []int{0, 1, 3}},
		{"a false end of B", func(e []Entry) { e[1].Child.HoleFirst = true }, 12 * slot, []int{0, 1, 3}},

		// The new A is judged after the old top node was fetched, and before the old A.
		{"a false used of the new A", func(e []Entry) { e[0].Child.Used = 5 * slot }, 11 * slot, []int{0}},
	} {
		k := f.write0(t)
		next, list := k.retop(t, tc.edit)
		if next.Used != tc.used {
			t.Fatalf("%s: the used of the new root is %d, want %d (ADR 0064 §13, test 26)", tc.name, next.Used, tc.used)
		}
		k.refuses(t, tc.name, next, list, k.refs(tc.nodes))
	}

	// Only the fetch of the old top node shows its shape.
	k := gridTestEdit(t, f.c, gridTestSlots(f.c, 3*slot, 0, 1, 2), Edit{3 * slot, 6 * slot, nil})
	next, list := k.retop(t, func(e []Entry) { e[0].Child.Used = 2 * slot })
	if next.Used != 2*slot {
		t.Fatalf("the used of the new root is %d, want 8192 (ADR 0064 §13, test 26)", next.Used)
	}
	k.refuses(t, "a false used of the old top node", next, list, k.refs([]int{0}))

	// The new top node is the old a0. The entry of A for it shows its true used, so
	// it is not fetched.
	k = gridTestEdit(t, f.c, f.d12, Edit{3 * slot, 3 * slot, nil})
	next = k.after.root
	next.Used--
	k.refuses(t, "a false used of a new top node that is the old a0", next, nil, k.refs([]int{0, 1}))

	// The old node over slots 6 to 11 has data in slot 6 only. The new top node gives
	// it 5 slots, and a hole after it.
	k = gridTestEdit(t, f.c, gridTestSlots(f.c, 12*slot, 0, 6), Edit{12 * slot, 12 * slot, gridTestNew(f.c, 12*slot, 0)})
	if len(k.before.nodes) != 3 || len(k.after.nodes) != 3 || k.before.nodes[2].span != 6*slot {
		t.Fatalf("there are %d old nodes and %d new ones, want 3 and 3, the last of 6 slots (ADR 0064 §2)", len(k.before.nodes),
			len(k.after.nodes))
	}
	right := k.after.nodes[0]
	short := right.entries[1]
	short.Span -= slot
	b := gridTestNewBlocks(t)
	top := gridTestNode(t, f.c.grid, b, 1, right.entries[0], short, Entry{Span: slot})
	ref := gridTestNodeRef(top)
	list = append(gridTestWithout(t, k.list, right.ref), Block{Ref: ref, Plaintext: b.blocks[ref]})
	k.refuses(t, "a false end of an old node", gridTestRoot(1, top), list, k.refs([]int{0, 1}))
}

// TestCheckOffTheSlots covers ADR 0064 §6, point 10: leaves and holes of a new
// node that do not begin or end at a slot. DecodeNode accepts each of these nodes.
func TestCheckOffTheSlots(t *testing.T) {
	const slot, half = 8192, 4096
	c := gridTestDataCut(t, slot, gridTestSmall[1])
	none := gridTestSlots(c, 0)
	data := gridTestSlots(c, 3*slot, 0, 1, 2)
	short := gridTestSlots(c, slot+5000, 0, 1)
	for _, tc := range []struct {
		name    string
		old     gridTestFile
		e       Edit
		entries func(k *gridTestChecked) []Entry
	}{
		{"a new leaf of half a slot", none, Edit{0, 3 * slot, gridTestNew(c, 3*slot, 0, 1)}, func(k *gridTestChecked) []Entry {
			return []Entry{gridTestNamed(c, k.file.slot(0), slot), gridTestNamed(c, k.file.slot(1), half), {Span: slot + half}}
		}},
		{"a new leaf that begins inside a slot", none, Edit{0, 3 * slot, gridTestNew(c, 3*slot, 0, 2)}, func(k *gridTestChecked) []Entry {
			return []Entry{gridTestNamed(c, k.file.slot(0), slot), {Span: half}, gridTestNamed(c, k.file.slot(2), slot), {Span: half}}
		}},
		{"an old leaf of half a slot", data, Edit{3 * slot, 3 * slot, gridTestNew(c, 3*slot, 0)}, func(k *gridTestChecked) []Entry {
			return []Entry{gridTestNamed(c, k.file.slot(0), slot), gridTestNamed(c, k.file.slot(1), half), {Span: half},
				gridTestNamed(c, k.file.slot(2), slot)}
		}},
		{"the leaf of a built slot has half a slot", short, Edit{slot + 5000, 3 * slot, nil}, func(k *gridTestChecked) []Entry {
			return []Entry{gridTestNamed(c, k.file.slot(0), slot), gridTestNamed(c, k.file.slot(1), half), {Span: slot + half}}
		}},
	} {
		k := gridTestEdit(t, c, tc.old, tc.e)
		next, list := k.hand(t, tc.entries(k)...)
		if next.Size != 3*slot {
			t.Fatalf("%s: the new root has %d bytes, want 24576 (ADR 0064 §6)", tc.name, next.Size)
		}
		if _, err := c.layout.DecodeNode(list[len(list)-1].Plaintext, Expect{Span: next.Size, Last: true, Top: true}); err != nil {
			t.Fatalf("%s: DecodeNode = %v, want nil, so that only point 10 is broken (ADR 0064 §6, §8)", tc.name, err)
		}
		k.refuses(t, tc.name, next, list, nil)
	}
}

// TestCheckOldTreeOffTheSlots covers ADR 0064 §6 and The test surface, P5: for an
// old tree whose leaves are not on slots, Check never returns nil for a new tree
// with other bytes. Which error it returns is not promised.
func TestCheckOldTreeOffTheSlots(t *testing.T) {
	const slot, half = 8192, 4096
	c := gridTestDataCut(t, slot, gridTestSmall[0])
	b := gridTestNewBlocks(t)
	h1 := gridTestBytes(1, half)
	first := gridTestLeaf(b, c.leaf, h1)
	top := gridTestNode(t, c.grid, b, 0, first, gridTestLeaf(b, c.leaf, gridTestBytes(2, half)),
		gridTestLeaf(b, c.leaf, gridTestBytes(3, slot)))
	old := gridTestRoot(0, top)
	trees := gridTestTrees(t, c, b)

	write := Edit{2 * slot, 2 * slot, gridTestNew(c, 2*slot, 1)}
	chunk := write.Chunks[0].Data
	made := gridTestNewBlocks(t)
	node := gridTestNode(t, c.grid, made, 0, Entry{Name: first.Name, Span: slot}, gridTestNamed(c, chunk, slot))
	ref := gridTestNodeRef(node)
	cut := make([]byte, 6000)
	copy(cut, h1)
	leaf := gridTestRef(c.leaf, cut)
	for _, tc := range []struct {
		name string
		e    Edit
		next Root
		list []Block
	}{
		{"a write to slot 1, and the first half of slot 0 is all of it", write, gridTestRoot(0, node),
			[]Block{{Ref: gridTestRef(c.leaf, chunk), Plaintext: chunk}, {Ref: ref, Plaintext: made.blocks[ref]}}},
		{"a cut in the second half of slot 0, and that half is lost", Edit{6000, 6000, nil},
			Root{Size: 6000, Used: 6000, Name: leaf.Name}, []Block{{Ref: leaf, Plaintext: cut}}},
	} {
		o := gridTestCheck(t, context.Background(), b, trees, old, tc.e, tc.next, tc.list)
		if o.end != gridTestReturned || o.err == nil {
			t.Errorf("%s: Check %s with %v, want any error: the bytes differ (ADR 0064 §6, The test surface, P5)", tc.name, o.end, o.err)
		}
	}
}

// TestCheckNames covers ADR 0064 §6 and §13, test 26: a wrong name that is used
// everywhere, and a Ref that is in the list twice.
func TestCheckNames(t *testing.T) {
	const slot = 4096
	f := gridTestFiles(t)
	k := f.write0(t)
	top := k.after.nodes[0]
	false32 := seal.Name(bytes.Repeat([]byte{1}, 32))
	next := k.after.root
	next.Name = false32
	list := append(gridTestWithout(t, k.list, top.ref),
		Block{Ref: block.Ref{Kind: seal.KindIndirect, Name: false32}, Plaintext: top.plaintext})
	k.refuses(t, "a wrong name of the new top node", next, list, nil)

	junk := Block{Ref: gridTestRef(seal.KindData, []byte("junk")), Plaintext: []byte("junk")}
	for name, twice := range map[string][]Block{
		"the leaf":                    k.list[:1],
		"the new top node":            k.list[len(k.list)-1:],
		"a block that is not reached": {junk, junk},
	} {
		k.refuses(t, name+" is in the list twice", k.after.root, slices.Concat(k.list, twice), nil)
	}

	// Two chunks with the name of the first.
	b := gridTestNewBlocks(t)
	x, y := gridTestBytes(1, slot), gridTestBytes(2, slot)
	a := gridTestLeaf(b, seal.KindData, x)
	node := gridTestNode(t, f.c.grid, b, 0, a, a)
	ref := gridTestNodeRef(node)
	list = []Block{
		{Ref: block.Ref{Kind: seal.KindData, Name: a.Name}, Plaintext: x},
		{Ref: block.Ref{Kind: seal.KindData, Name: a.Name}, Plaintext: y},
		{Ref: ref, Plaintext: b.blocks[ref]},
	}
	empty := gridTestNewBlocks(t)
	o := gridTestCheck(t, context.Background(), empty, gridTestTrees(t, f.c, empty), Root{}, Edit{0, 2 * slot, []Chunk{{0, x}, {1, y}}},
		gridTestRoot(0, node), list)
	if o != gridTestMismatch {
		t.Errorf("one name for two chunks: Check %s with %v, want ErrMismatch (ADR 0064 §6, §13 test 26)", o.end, o.err)
	}
	gridTestInOrder(t, "one name for two chunks", empty, nil)
}

// TestCheckBuiltSlot covers ADR 0064 §6, point 4, and §13, test 26: a wrong slot
// at Keep. What the list alone can refute is judged before the old leaf is
// fetched.
func TestCheckBuiltSlot(t *testing.T) {
	f := gridTestFiles(t)
	k := f.grow(t)
	flipped := func(at int) gridTestFile {
		p := slices.Clone(k.file.slot(2))
		p[at] ^= 1
		return gridTestWith(k.file, 2, p)
	}
	for _, at := range []int{100, 4095} {
		k.refusesFile(t, fmt.Sprintf("byte %d of the built slot is not zero", at), flipped(at), k.refs([]int{0}))
	}
	for _, at := range []int{0, 99} {
		k.refusesFile(t, fmt.Sprintf("byte %d of the built slot is wrong", at), flipped(at), k.refs([]int{0}, 2))
	}
	k.refusesFile(t, "the built slot is a hole", gridTestWith(k.file, 2, nil), k.refs([]int{0}, 2))

	list := slices.Clone(k.list)
	if list[0].Ref.Kind != seal.KindData {
		t.Fatalf("the first block of the list has the kind %v, want the leaf of the built slot (ADR 0064 §13)", list[0].Ref.Kind)
	}
	list[0].Plaintext = list[0].Plaintext[:4095]
	k.refuses(t, "the leaf of the built slot is one byte short", k.after.root, list, k.refs([]int{0}))
}

// TestCheckUnlistedBuiltLeaf covers ADR 0064 §6, points 4 and 7, and §13, test 26:
// the leaf of a built slot that is not in the list must be the old one, at the
// same place with the same span. Its bytes are then those that are fetched.
func TestCheckUnlistedBuiltLeaf(t *testing.T) {
	const slot = 4096
	ctx := context.Background()
	f := gridTestFiles(t)
	c := f.c

	// Both begin with the same 100 bytes, and Keep is after them.
	full := gridTestBytes(2, slot)
	padded := make([]byte, slot)
	copy(padded, full[:100])
	first, last := gridTestBytes(1, slot), gridTestBytes(3, slot)
	leaf := gridTestRef(c.leaf, padded)
	one := func(p []byte) *gridTestChecked {
		return gridTestEdit(t, c, gridTestOf(c, slot, [][]byte{p}), Edit{100, slot, nil})
	}
	three := func(p []byte) *gridTestChecked {
		return gridTestEdit(t, c, gridTestOf(c, 3*slot, [][]byte{first, p, last}), Edit{slot + 100, 3 * slot, nil})
	}

	k := one(padded)
	if k.after.root != k.root {
		t.Fatalf("the new root of one slot is %+v, want the old one, %+v (ADR 0064 §6, point 4)", k.after.root, k.root)
	}
	k.check(t, "one slot, and its old leaf is right", ctx, k.root, nil, gridTestAccept, k.refs(nil, 0))
	next := k.root
	next.Name = seal.Name{1}
	k.refuses(t, "one slot, and a leaf that nobody has stored", next, nil, nil)
	k = one(full)
	k.refuses(t, "one slot, and its old leaf has data after Keep", k.root, nil, k.refs(nil, 0))

	k = three(padded)
	k.check(t, "3 slots, and the old leaf of slot 1 is right", ctx, k.after.root, gridTestWithout(t, k.list, leaf), gridTestAccept,
		k.refs([]int{0}, 1))
	next, list := k.hand(t, gridTestNamed(c, first, slot), Entry{Name: seal.Name{1}, Span: slot}, Entry{Span: slot})
	k.refuses(t, "3 slots, and a leaf in slot 1 that nobody has stored", next, gridTestWithout(t, list, leaf), k.refs([]int{0}))
	k = three(full)
	next, list = k.hand(t, gridTestNamed(c, first, slot), gridTestNamed(c, full, slot), Entry{Span: slot})
	k.refuses(t, "3 slots, and the old leaf of slot 1 has data after Keep", next, gridTestWithout(t, list, leaf),
		k.refs([]int{0}, 1))

	// The old leaf has a span of 100 bytes, so it is another one by point 7.
	k = gridTestEdit(t, c, f.short, Edit{2*slot + 100, 3 * slot, nil})
	next, list = k.hand(t, gridTestNamed(c, f.short.slot(0), slot), gridTestNamed(c, f.short.slot(1), slot),
		gridTestNamed(c, f.short.slot(2), slot))
	k.refuses(t, "growth, and the short old leaf has the span of a slot", next,
		gridTestWithout(t, list, gridTestRef(c.leaf, k.file.slot(2))), k.refs([]int{0}))
}

// TestCheckBuiltSlotOfTheInodeFile covers ADR 0064 §6 and §13, test 25: a built
// slot whose leaf is an inode-file block.
func TestCheckBuiltSlotOfTheInodeFile(t *testing.T) {
	const slot = 65536
	c := gridTestInodeCut(gridTestSmall[0])
	k := gridTestEdit(t, c, gridTestSlots(c, 2*slot+100, 0, 1, 2), Edit{2*slot + 100, 6 * slot, nil})
	k.accepts(t, "the inode file grows", k.refs([]int{0}, 2))
	k = gridTestEdit(t, c, gridTestSlots(c, 3*slot, 0, 1, 2), Edit{slot + 100, slot + 100, nil})
	k.accepts(t, "the inode file is cut inside a block", k.refs([]int{0}, 1))
}

// TestCheckLeafOfZeros covers ADR 0064 §6, points 3 and 4: where all bytes are
// zero, a leaf is right, and not only a hole.
func TestCheckLeafOfZeros(t *testing.T) {
	const slot = 4096
	ctx := context.Background()
	c := gridTestDataCut(t, slot, gridTestSmall[0])
	zeros := make([]byte, slot)
	stored := Block{Ref: gridTestRef(c.leaf, zeros), Plaintext: zeros}
	first, last := gridTestBytes(1, slot), gridTestBytes(3, slot)

	k := gridTestEdit(t, c, gridTestSlots(c, slot, 0), Edit{slot, slot, gridTestZeros(c, slot, 0)})
	next := Root{Size: slot, Used: slot, Name: stored.Ref.Name}
	k.check(t, "a chunk of zeros is the only leaf", ctx, next, []Block{stored}, gridTestAccept, nil)

	old := gridTestOf(c, 3*slot, [][]byte{first, gridTestBytes(2, slot), last})
	k = gridTestEdit(t, c, old, Edit{3 * slot, 3 * slot, gridTestZeros(c, 3*slot, 1)})
	next, list := k.hand(t, gridTestNamed(c, first, slot), gridTestNamed(c, zeros, slot), gridTestNamed(c, last, slot))
	k.check(t, "a chunk of zeros is a leaf under a node", ctx, next, append(list, stored), gridTestAccept, k.refs([]int{0}))

	late := gridTestBytes(2, slot)
	clear(late[:100])
	k = gridTestEdit(t, c, gridTestOf(c, 3*slot, [][]byte{first, late, last}), Edit{slot + 100, 3 * slot, nil})
	next, list = k.hand(t, gridTestNamed(c, first, slot), gridTestNamed(c, zeros, slot), Entry{Span: slot})
	k.check(t, "a built slot of zeros is a leaf", ctx, next, append(list, stored), gridTestAccept, k.refs([]int{0}, 1))
}

// TestCheckInlineTail covers ADR 0064 §6 and §13, test 26: bytes at Keep or after
// it that come back in an inline file. They are judged before the old leaf is
// fetched.
func TestCheckInlineTail(t *testing.T) {
	f := gridTestFiles(t)
	inline := gridTestSlots(f.c, 100, 0)

	k := gridTestEdit(t, f.c, inline, Edit{0, 100, nil})
	if k.after.root != (Root{Size: 100, Used: 100}) {
		t.Fatalf("the new root is %+v, want 100 inline zeros (ADR 0064 §6)", k.after.root)
	}
	k.accepts(t, "an inline file, Keep 0", nil)
	k.refuses(t, "an inline file, Keep 0, and the old root", k.root, nil, nil)
	for _, at := range []int{0, 99} {
		next := k.after.root
		next.Inline[at] = 1
		k.refuses(t, fmt.Sprintf("an inline file, Keep 0, and byte %d is not zero", at), next, nil, nil)
	}

	for _, tc := range []struct {
		name   string
		old    gridTestFile
		nodes  []int
		leaves []uint64
	}{
		{"F6", f.f6, []int{0, 1}, []uint64{0}},
		{"an inline file", inline, nil, nil},
	} {
		k := gridTestEdit(t, f.c, tc.old, Edit{50, 100, nil})
		for _, at := range []int{49, 50, 99} {
			want := k.refs(tc.nodes)
			if at < 50 {
				want = k.refs(tc.nodes, tc.leaves...)
			}
			next := k.after.root
			next.Inline[at] ^= 1
			k.refuses(t, fmt.Sprintf("%s, a cut to 50 bytes and growth to 100, byte %d is wrong", tc.name, at), next, nil, want)
		}
	}
	k = gridTestEdit(t, f.c, inline, Edit{50, 100, nil})
	k.refuses(t, "an inline file, a cut to 50 bytes and growth to 100, and the old root", k.root, nil, nil)
}

// TestCheckInline covers ADR 0064 §6 and The test surface, P5: one wrong byte in
// an inline root.
func TestCheckInline(t *testing.T) {
	f := gridTestFiles(t)
	for _, tc := range []struct {
		name   string
		old    gridTestFile
		e      Edit
		nodes  []int
		leaves []uint64
	}{
		{"F6, a cut to 100 bytes", f.f6, Edit{100, 100, nil}, []int{0, 1}, []uint64{0}},
		{"a chunk of 100 bytes", gridTestSlots(f.c, 100, 0), Edit{100, 100, gridTestNew(f.c, 100, 0)}, nil, nil},
	} {
		k := gridTestEdit(t, f.c, tc.old, tc.e)
		for _, at := range []int{0, 99} {
			next := k.after.root
			next.Inline[at] ^= 1
			k.refuses(t, fmt.Sprintf("%s, byte %d is wrong", tc.name, at), next, k.list, k.refs(tc.nodes, tc.leaves...))
		}
	}
}

// TestCheckLevelLeftOut covers ADR 0064 §13, The named cases of test 26: the new
// top node names an old node of level 0 where one of level 1 must be.
func TestCheckLevelLeftOut(t *testing.T) {
	const slot = 4096
	f := gridTestFiles(t)
	k := gridTestEdit(t, f.c, gridTestSlots(f.c, 24*slot, 0, 6, 23), Edit{24 * slot, 24 * slot, gridTestNew(f.c, 24*slot, 9)})
	if len(k.before.nodes) != 4 || len(k.after.nodes[0].entries) != 2 {
		t.Fatalf("there are %d old nodes and %d entries in the new top node, want 4 and 2 (ADR 0064 §13, test 26)", len(k.before.nodes),
			len(k.after.nodes[0].entries))
	}
	x := k.before.nodes[3]
	next, list := k.retop(t, func(e []Entry) { e[1] = Entry{Name: x.ref.Name, Span: x.span, Child: x.shape} })
	if x.span != 12*slot || next.Depth != 3 {
		t.Fatalf("the old node spans %d and the new depth is %d, want 49152 and 3 (ADR 0064 §13, test 26)", x.span, next.Depth)
	}
	k.refuses(t, "a level is left out", next, list, k.refs([]int{0, 2}))
}

// TestCheckEndNotFilled covers ADR 0064 §6, point 10, and §13, The named cases of
// test 26: the last leaf had to grow, and did not.
func TestCheckEndNotFilled(t *testing.T) {
	for _, tc := range []struct {
		slot uint32
		last int
	}{{4096, 100}, {8192, 5000}} {
		what := fmt.Sprintf("the end is not filled, slots of %d bytes", tc.slot)
		c := gridTestDataCut(t, tc.slot, gridTestReal)
		full, last := gridTestBytes(1, int(tc.slot)), gridTestBytes(2, tc.last)
		size := 1639*c.slot + uint64(tc.last)
		old := gridTestFile{size: size, slotLen: c.slot, slot: func(i uint64) []byte {
			if i == 1639 {
				return last
			}
			return full
		}}
		k := gridTestEdit(t, c, old, Edit{Keep: size, Size: size + 10*c.slot})
		if len(k.before.nodes) != 3 {
			t.Fatalf("%s: there are %d old nodes, want 3 (ADR 0064 §2)", what, len(k.before.nodes))
		}
		b := gridTestNewBlocks(t)
		top := gridTestNode(t, c.grid, b, 1, append(slices.Clone(k.before.nodes[0].entries), Entry{Span: 10 * c.slot})...)
		ref := gridTestNodeRef(top)
		k.refuses(t, what, gridTestRoot(1, top), []Block{{Ref: ref, Plaintext: b.blocks[ref]}}, k.refs([]int{0, 2}))
	}

	const slot = 8192
	c := gridTestDataCut(t, slot, gridTestSmall[0])
	k := gridTestEdit(t, c, gridTestSlots(c, 5000, 0), Edit{Keep: 5000, Size: 3 * slot})
	b := gridTestNewBlocks(t)
	top := gridTestNode(t, c.grid, b, 0, Entry{Name: k.root.Name, Span: 5000}, Entry{Span: 3*slot - 5000})
	ref := gridTestNodeRef(top)
	k.refuses(t, "the end is not filled, from depth 0", gridTestRoot(0, top), []Block{{Ref: ref, Plaintext: b.blocks[ref]}}, nil)
}

// TestCheckNodeTooLong covers ADR 0064 §6, How it runs: a node that DecodeNode
// refuses is never named. This one has 1639 entries, which is over 65,536 bytes.
func TestCheckNodeTooLong(t *testing.T) {
	const slot, n = 4096, 1639
	c := gridTestDataCut(t, slot, gridTestReal)
	made := gridTestNewBlocks(t)
	p := gridTestBytes(1, slot)
	leaf := gridTestLeaf(made, seal.KindData, p)
	node := gridTestNode(t, grid{1639, 1639, 1310, 3}, made, 0, slices.Repeat([]Entry{leaf}, n)...)
	ref := gridTestNodeRef(node)
	e := Edit{Size: n * slot}
	for i := range uint64(n) {
		e.Chunks = append(e.Chunks, Chunk{Index: i, Data: p})
	}

	b := gridTestNewBlocks(t)
	b.onName(func(k seal.Kind, plaintext []byte) (block.Ref, error) {
		if len(plaintext) > 65536 {
			return block.Ref{}, errors.New("the block is too long")
		}
		return gridTestRef(k, plaintext), nil
	})
	o := gridTestCheck(t, context.Background(), b, gridTestTrees(t, c, b), Root{}, e, gridTestRoot(0, node), []Block{
		{Ref: block.Ref{Kind: seal.KindData, Name: leaf.Name}, Plaintext: p},
		{Ref: ref, Plaintext: made.blocks[ref]},
	})
	if o != gridTestMismatch || b.named() != 0 {
		t.Errorf("a node of 1639 entries: Check %s with %v after %d calls of Name, want ErrMismatch and none (ADR 0064 §6, §13 test 26)",
			o.end, o.err, b.named())
	}
	gridTestInOrder(t, "a node of 1639 entries", b, nil)
}

// TestCheckBlamesTheBucket covers ADR 0064 §12 and §13, test 27: what the bucket
// did wrong is not ErrMismatch.
func TestCheckBlamesTheBucket(t *testing.T) {
	f := gridTestFiles(t)
	k := f.write0(t)
	k.blocks.remove(k.before.nodes[0].ref)
	k.blocks.lacks = true
	k.fails(t, "the old top node is missing", k.refs([]int{0}))

	k = f.write0(t)
	a0 := k.before.nodes[3].ref
	k.blocks.change(a0, gridTestMagic)
	k.malformed(t, "a0 is damaged", a0, RuleMagic, k.refs([]int{0, 1, 3}))

	k = f.grow(t)
	leaf := gridTestRef(seal.KindData, f.short.slot(2))
	k.blocks.remove(leaf)
	k.blocks.lacks = true
	k.fails(t, "the old leaf of the built slot is missing", k.refs([]int{0}, 2))

	k = f.grow(t)
	k.blocks.change(leaf, func(p []byte) []byte { return p[:len(p)-1] })
	k.malformed(t, "the old leaf of the built slot is one byte short", leaf, RuleLeaf, k.refs([]int{0}, 2))

	// The old tree has the higher level here, so its nodes are opened alone.
	cut := Edit{3 * f.c.slot, 3 * f.c.slot, nil}
	k = gridTestEdit(t, f.c, f.d12, cut)
	k.blocks.remove(k.before.nodes[0].ref)
	k.blocks.lacks = true
	k.fails(t, "a cut to 3 slots, and the old top node is missing", k.refs([]int{0}))
	k = gridTestEdit(t, f.c, f.d12, cut)
	a := k.before.nodes[1].ref
	k.blocks.change(a, gridTestMagic)
	k.malformed(t, "a cut to 3 slots, and A is damaged", a, RuleMagic, k.refs([]int{0, 1}))
}

// TestCheckNeedsNoOther covers ADR 0064 §13, test 27: damage that the splice did
// not need is not seen.
func TestCheckNeedsNoOther(t *testing.T) {
	const slot = 4096
	f := gridTestFiles(t)

	// The fake has no leaf here, so the short last one is missing.
	c := gridTestDataCut(t, slot, gridTestReal)
	k := gridTestEdit(t, c, gridTestSlots(c, 12388, 0, 1, 2, 3), Edit{12388, 12388, gridTestNew(c, 12388, 0)})
	k.accepts(t, "12,388 bytes, and the last leaf is missing", k.refs([]int{0}))

	k = gridTestEdit(t, f.c, gridTestSlots(f.c, 9*slot, gridTestFrom(0, 9)...), Edit{3 * slot, 9 * slot, nil})
	k.blocks.remove(k.before.nodes[1].ref)
	k.accepts(t, "9 slots, and the first node is missing", k.refs([]int{0}))

	k = gridTestEdit(t, f.c, f.e12, Edit{12 * slot, 12 * slot, gridTestNew(f.c, 12*slot, gridTestFrom(3, 11)...)})
	k.blocks.remove(k.before.nodes[1].ref)
	k.accepts(t, "E12 with data in slots 3 to 10, and the first node is missing", k.refs([]int{0, 2}))
}

// TestCheckLetsGo covers ADR 0064 §6, Memory, and §13, test 27: at each fetch only
// the old nodes above are held.
func TestCheckLetsGo(t *testing.T) {
	const slot = 4096
	f := gridTestFiles(t)
	k := gridTestEdit(t, f.c, f.d12, Edit{12 * slot, 12 * slot, gridTestZeros(f.c, 12*slot, gridTestFrom(3, 11)...)})
	k.blocks.judges = true
	k.accepts(t, "D12, zeros in slots 3 to 10", k.refs([]int{0, 1, 4, 2, 5, 6}))

	// The new nodes come from the bucket here, since none of them is in the list.
	k = gridTestEdit(t, f.c, f.d12, Edit{12 * slot, 12 * slot, []Chunk{{0, f.d12.slot(0)}, {6, f.d12.slot(6)}}})
	if len(k.list) != 2 {
		t.Fatalf("the shortest list has %d blocks, want the 2 leaves (ADR 0064 §13, The list of a test)", len(k.list))
	}
	k.blocks.judges = true
	k.check(t, "D12, its old bytes in slots 0 and 6", context.Background(), k.after.root, k.list, gridTestAccept,
		k.refs([]int{0, 1, 3, 2, 5}))

	// The node over slots 0 to 2 is judged at the two fetches after it.
	k = gridTestEdit(t, f.c, f.f6, Edit{3*slot + 1000, 3*slot + 1000, gridTestNew(f.c, 3*slot+1000, 0)})
	k.blocks.judges = true
	k.accepts(t, "F6, new bytes in slot 0 and a cut inside slot 3", k.refs([]int{0, 1, 2}, 3))
}

// TestCheckInvalid covers ADR 0064 §10 and The test surface, P5: an Edit that
// breaks its contract. The new root is malformed too, and is judged later.
func TestCheckInvalid(t *testing.T) {
	const slot = 4096
	s, _ := gridTestD12(t)
	next := Root{Size: 8192, Used: 8192, Name: seal.Name{1}}
	largest := s.cut.layout.MaxSize()
	full, short := gridTestBytes(1, slot), gridTestBytes(2, 100)
	for _, tc := range []struct {
		name string
		e    Edit
	}{
		{"Size above MaxSize", Edit{12 * slot, largest + 1, nil}},
		{"Size above MaxSize, Keep 0", Edit{0, largest + 1, nil}},
		{"Keep above Size", Edit{12 * slot, 12*slot - 1, nil}},
		{"Keep above the old size", Edit{12*slot + 1, 13 * slot, nil}},
		{"an Index twice", Edit{12 * slot, 12 * slot, []Chunk{{3, full}, {3, full}}}},
		{"an Index below the one before it", Edit{12 * slot, 12 * slot, []Chunk{{3, full}, {2, full}}}},
		{"an Index that is the number of slots", Edit{12 * slot, 12 * slot, []Chunk{{12, full}}}},
		{"the same, after a short last slot", Edit{11 * slot, 11*slot + 100, []Chunk{{12, short}}}},
		{"an Index of 2^52", Edit{12 * slot, 12 * slot, []Chunk{{1 << 52, full}}}},
		{"an Index of 2^64 - 1", Edit{12 * slot, 12 * slot, []Chunk{{1<<64 - 1, full}}}},
		{"an Index of 2^52, Keep 0", Edit{0, 12 * slot, []Chunk{{1 << 52, full}}}},
		{"a full slot, one byte short", Edit{12 * slot, 12 * slot, []Chunk{{0, full[:slot-1]}}}},
		{"a full slot, one byte long", Edit{12 * slot, 12 * slot, []Chunk{{0, gridTestBytes(1, slot+1)}}}},
		{"a short last slot, one byte short", Edit{11 * slot, 11*slot + 100, []Chunk{{11, short[:99]}}}},
		{"a short last slot, one byte long", Edit{11 * slot, 11*slot + 100, []Chunk{{11, full[:101]}}}},
		{"an inline Size, one byte short", Edit{100, 100, []Chunk{{0, short[:99]}}}},
		{"an inline Size, one byte long", Edit{100, 100, []Chunk{{0, full[:101]}}}},
		{"a chunk with Size 0", Edit{0, 0, []Chunk{{0, full}}}},
		{"an empty chunk with Size 0", Edit{0, 0, []Chunk{{0, nil}}}},
	} {
		o := gridTestCheck(t, context.Background(), s.blocks, s.trees, s.root, tc.e, next, nil)
		if o != (gridTestOutcome{end: gridTestReturned, err: ErrInvalid}) {
			t.Errorf("%s: Check %s with %v, want ErrInvalid as it is (ADR 0064 §10, §12, The test surface, P5)", tc.name, o.end, o.err)
		}
		gridTestInOrder(t, tc.name, s.blocks, nil)
	}
}

// TestCheckOrder covers ADR 0064 §12, What is checked before any fetch: the old
// root comes before the Edit, and the new root before the list.
func TestCheckOrder(t *testing.T) {
	const slot = 4096
	k := gridTestFiles(t).write0(t)
	bad := Root{Size: 8192, Used: 8192, Name: seal.Name{1}}
	twice := slices.Concat(k.list, k.list[:1])
	k.refuses(t, "a malformed new root, and a Ref twice", bad, twice, nil)

	k.root = bad
	for name, e := range map[string]Edit{"a right Edit": {2 * slot, 2 * slot, nil}, "Keep above Size": {3, 2, nil}} {
		k.e = e
		what := "a malformed old root, and " + name
		o := gridTestCheck(t, context.Background(), k.blocks, k.trees, k.root, k.e, bad, twice)
		gridTestWantMalformed(t, what, o.err, block.Ref{}, RuleRootShape)
		gridTestInOrder(t, what, k.blocks, nil)
	}
}

// TestCheckMalformedNewRoot covers ADR 0064, The test surface, P5: a new root that
// CheckRoot refuses is ErrMismatch, and never a *MalformedError.
func TestCheckMalformedNewRoot(t *testing.T) {
	const slot = 4096
	f := gridTestFiles(t)
	tree := f.write0(t)
	inline := gridTestEdit(t, f.c, f.f6, Edit{100, 100, nil})
	hole := gridTestEdit(t, f.c, gridTestSlots(f.c, 2*slot), Edit{2 * slot, 3 * slot, nil})
	still := gridTestEdit(t, f.c, f.d12, Edit{12 * slot, 12 * slot, nil})
	for _, tc := range []struct {
		name string
		k    *gridTestChecked
		edit func(r *Root)
	}{
		{"a tree, Size above MaxSize", tree, func(r *Root) { r.Size = f.c.layout.MaxSize() + 1 }},
		{"a tree, Depth 17", tree, func(r *Root) { r.Depth = 17 }},
		{"a tree, Depth 0", tree, func(r *Root) { r.Depth = 0 }},
		{"a tree without a name", tree, func(r *Root) { r.Name = seal.Name{} }},
		{"a tree, Used 0", tree, func(r *Root) { r.Used = 0 }},
		{"a tree, Used above Size", tree, func(r *Root) { r.Used = r.Size + 1 }},
		{"a tree with an inline byte", tree, func(r *Root) { r.Inline[0] = 1 }},
		{"an inline file, a byte after its end", inline, func(r *Root) { r.Inline[100] = 1 }},
		{"an inline file, Used 99", inline, func(r *Root) { r.Used = 99 }},
		{"an inline file with a name", inline, func(r *Root) { r.Name = seal.Name{1} }},
		{"a hole, Used 1", hole, func(r *Root) { r.Used = 1 }},
		{"an Edit that changes nothing, Used 0", still, func(r *Root) { r.Used = 0 }},
	} {
		next := tc.k.after.root
		tc.edit(&next)
		if err := f.c.layout.CheckRoot(next); err == nil {
			t.Fatalf("%s: CheckRoot = nil, want an error (ADR 0064 §8)", tc.name)
		}
		tc.k.refuses(t, tc.name, next, tc.k.list, nil)
	}
}

// TestCheckIgnoresAFalseUsed covers ADR 0064 §6, What it finds, and what it does
// not: a false used of the old root that CheckRoot accepts.
func TestCheckIgnoresAFalseUsed(t *testing.T) {
	k := gridTestFiles(t).write0(t)
	k.root.Used = 11 * 4096
	k.accepts(t, "a false used in the old root", k.refs([]int{0, 1, 3}))
}

// gridTestNameAt does act at the call number at of Name, from 0, and gives the
// true Ref at each other one.
func gridTestNameAt(at int, act func() (block.Ref, error)) gridTestNaming {
	n := 0
	return func(k seal.Kind, plaintext []byte) (block.Ref, error) {
		n++
		if n == at+1 {
			return act()
		}
		return gridTestRef(k, plaintext), nil
	}
}

// TestCheckName covers ADR 0064, The test surface, P5: Name is called once for
// each node of the list that is opened, and its error ends the call.
func TestCheckName(t *testing.T) {
	ctx := context.Background()
	f := gridTestFiles(t)
	k := f.write0(t)
	for name, list := range map[string][]Block{"the shortest list": k.list, "all blocks": gridTestWhole(k.after)} {
		k.check(t, name, ctx, k.after.root, list, gridTestAccept, k.refs([]int{0, 1, 3}))
		if n := k.blocks.named(); n != 3 {
			t.Errorf("%s: Check calls Name %d times, want 3 (ADR 0064, The test surface, P5)", name, n)
		}
	}

	// The new node is judged before the old one there is fetched.
	fault := errors.New("the error of the test")
	for at, nodes := range [][]int{nil, {0}, {0, 1}} {
		what := fmt.Sprintf("call %d of Name fails", at)
		k.blocks.onName(gridTestNameAt(at, func() (block.Ref, error) { return block.Ref{}, fault }))
		k.check(t, what, ctx, k.after.root, k.list, gridTestOutcome{end: gridTestReturned, err: fault}, k.refs(nodes))
		if n := k.blocks.named(); n != at+1 {
			t.Errorf("%s: Check calls Name %d times, want %d (ADR 0064, The test surface, P5)", what, n, at+1)
		}
	}
}

// TestCheckErrorOfFetch covers ADR 0064 §12: an error of Fetch is returned as it
// is, and no call follows it.
func TestCheckErrorOfFetch(t *testing.T) {
	const a = 1
	f := gridTestFiles(t)
	for name, err := range map[string]error{
		"a closed layer":                  &block.Error{Op: "fetch", Err: block.ErrClosed},
		"an error that is no block.Error": errors.New("the error of the test"),
	} {
		k := f.write0(t)
		k.blocks.onFetch(k.before.nodes[a].ref, gridTestFail(err))
		k.check(t, name, context.Background(), k.after.root, k.list, gridTestOutcome{end: gridTestReturned, err: err},
			k.refs([]int{0, a}))
		if n := k.blocks.named(); n != 2 {
			t.Errorf("%s: Check calls Name %d times, want 2, both before the error (ADR 0064, The test surface, P5)", name, n)
		}
	}
}

// TestCheckCtx covers ADR 0064 §6 and §12: Check looks at ctx only through Fetch.
func TestCheckCtx(t *testing.T) {
	const slot = 4096
	f := gridTestFiles(t)
	ended, cancel := context.WithCancel(context.Background())
	cancel()

	k := gridTestEdit(t, f.c, f.d12, Edit{0, 5*slot + 10, gridTestNew(f.c, 5*slot+10, 0, 5)})
	k.blocks.heeds = true
	k.check(t, "an ended ctx, Keep 0", ended, k.after.root, k.list, gridTestAccept, nil)

	k = f.write0(t)
	k.blocks.heeds = true
	k.check(t, "an ended ctx, and a write", ended, k.after.root, k.list,
		gridTestOutcome{end: gridTestReturned, err: context.Canceled}, k.refs([]int{0}))

	// Here Fetch succeeds although ctx has ended.
	for name, k := range map[string]*gridTestChecked{"a write": f.write0(t), "a built slot": f.grow(t)} {
		nodes, leaves := []int{0, 1, 3}, []uint64(nil)
		if name == "a built slot" {
			nodes, leaves = []int{0}, []uint64{2}
		}
		ctx := &gridTestCounting{Context: ended}
		k.check(t, "an ended ctx that Fetch ignores, "+name, ctx, k.after.root, k.list, gridTestAccept, k.refs(nodes, leaves...))
		if errs, dones := ctx.errs.Load(), ctx.dones.Load(); errs != 0 || dones != 0 {
			t.Errorf("%s: Check calls Err %d times and Done %d times, want never (ADR 0064 §6)", name, errs, dones)
		}
	}
}

// TestCheckPanicAndGoexit covers ADR 0064, The test surface, P5: a panic or a
// Goexit of Fetch or of Name goes on to the caller.
func TestCheckPanicAndGoexit(t *testing.T) {
	const a = 1
	ctx := context.Background()
	f := gridTestFiles(t)
	value := &struct{ name string }{"the value of the test"}
	for _, tc := range []struct {
		name  string
		fetch gridTestAction
		act   func() (block.Ref, error)
		want  gridTestOutcome
	}{
		{"a panic", gridTestPanic(value), func() (block.Ref, error) { panic(value) },
			gridTestOutcome{end: gridTestPanicked, value: value}},
		{"a Goexit", gridTestExit, func() (block.Ref, error) {
			runtime.Goexit()
			return block.Ref{}, nil
		}, gridTestOutcome{end: gridTestExited}},
	} {
		k := f.write0(t)
		k.blocks.onFetch(k.before.nodes[a].ref, tc.fetch)
		k.check(t, tc.name+" of Fetch", ctx, k.after.root, k.list, tc.want, k.refs([]int{0, a}))
		k = f.write0(t)
		k.blocks.onName(gridTestNameAt(1, tc.act))
		k.check(t, tc.name+" of Name", ctx, k.after.root, k.list, tc.want, k.refs([]int{0}))
	}
}

// TestCheckTwice covers ADR 0064, The test surface, P5: two calls at once share
// all arguments, on one Trees.
func TestCheckTwice(t *testing.T) {
	f := gridTestFiles(t)
	for name, k := range map[string]*gridTestChecked{"a write": f.write0(t), "a built slot": f.grow(t)} {
		for range 10 {
			var errs [2]error
			var wg sync.WaitGroup
			start := make(chan struct{})
			for i := range errs {
				wg.Add(1)
				go func() {
					defer wg.Done()
					<-start
					errs[i] = k.trees.Check(context.Background(), k.root, k.e, k.after.root, k.list)
				}()
			}
			close(start)
			wg.Wait()
			for i, err := range errs {
				if err != nil {
					t.Errorf("%s: check %d of two at once = %v, want nil (ADR 0064, The test surface, P5)", name, i, err)
				}
			}
		}
	}
}

// TestCheckNilAndEmpty covers ADR 0064, The test surface, P5: nil and empty Chunks
// are the same, and so are nil and empty lists.
func TestCheckNilAndEmpty(t *testing.T) {
	const slot = 4096
	ctx := context.Background()
	f := gridTestFiles(t)
	for _, chunks := range [][]Chunk{nil, {}} {
		for _, list := range [][]Block{nil, {}} {
			what := fmt.Sprintf("Chunks nil is %v, the list nil is %v", chunks == nil, list == nil)
			k := gridTestEdit(t, f.c, f.d12, Edit{3 * slot, 3 * slot, chunks})
			k.check(t, what+", a cut", ctx, k.after.root, list, gridTestAccept, k.refs([]int{0, 1, 3}))
			k.refuses(t, what+", a cut, and another root", Root{Size: 3 * slot}, list, k.refs([]int{0, 1, 3}))
			k = gridTestEdit(t, f.c, f.d12, Edit{12 * slot, 12 * slot, chunks})
			k.check(t, what+", no change", ctx, k.root, list, gridTestAccept, nil)
		}
	}
}

// gridTestPool gives the slots of the systematic part. Nobody may change them.
type gridTestPool struct {
	full  [][]byte
	zeros []byte
	turn  int
}

func gridTestNewPool() *gridTestPool {
	p := &gridTestPool{zeros: make([]byte, 4096)}
	for i := range uint64(64) {
		p.full = append(p.full, gridTestBytes(1000+i, 4096))
	}
	return p
}

// data gives n bytes, none of them zero. The next call gives others.
func (p *gridTestPool) data(n uint64) []byte {
	p.turn++
	return p.full[p.turn%len(p.full)][:n]
}

// kind gives n bytes: a hole for 0, data for 1, and data only in the last byte
// for 2.
func (p *gridTestPool) kind(kind int, n uint64) []byte {
	switch kind {
	case 0:
		return nil
	case 1:
		return p.data(n)
	}
	tail := make([]byte, n)
	tail[n-1] = 7
	return tail
}

// gridTestSketch writes what each slot of f has. For a file with very many slots it gives
// only their number.
func gridTestSketch(f gridTestFile) string {
	if n := f.slots(); n > 10000 {
		return fmt.Sprintf("%d slots, not shown", n)
	}
	var words []string
	for i := range f.slots() {
		p := f.slot(i)
		word := "data"
		switch {
		case gridTestZero(p):
			word = "hole"
		case p[0] == 0:
			word = "tail"
		}
		if n := f.size - i*f.slotLen; n < f.slotLen {
			word += fmt.Sprintf("(%d)", n)
		}
		words = append(words, word)
	}
	return strings.Join(words, " ")
}

// text describes k, so that a failure can be made again by hand.
func (k *gridTestChecked) text() string {
	var chunks []string
	for _, ch := range k.e.Chunks {
		what := "data"
		if gridTestZero(ch.Data) {
			what = "zeros"
		} else if ch.Data[0] == 0 {
			what = "tail"
		}
		chunks = append(chunks, fmt.Sprintf("%d: %d bytes of %s", ch.Index, len(ch.Data), what))
	}
	return fmt.Sprintf("the grid is %+v, the old file has %d bytes in the slots [%s], and the Edit has Keep %d, Size %d and Chunks [%s]",
		k.cut.grid, k.old.size, gridTestSketch(k.old), k.e.Keep, k.e.Size, strings.Join(chunks, ", "))
}

// gridTestTally counts the systematic part.
type gridTestTally struct {
	pool   *gridTestPool
	cases  int
	faults int
}

// judge checks that the right result of k gives nil. For every gridTestEvery-th
// case it then puts one fault after another into the result, and each must give
// ErrMismatch. It ends the test at the first failure.
func (n *gridTestTally) judge(t *testing.T, what string, k *gridTestChecked) {
	t.Helper()
	call := func(next Root, list []Block) error {
		k.blocks.clear()
		return k.trees.Check(context.Background(), k.root, k.e, next, list)
	}
	if err := call(k.after.root, k.list); err != nil {
		t.Fatalf("%s, the shortest list: Check = %v, want nil (ADR 0064 §13, test 25)\n%s", what, err, k.text())
	}
	if err := call(k.after.root, gridTestWhole(k.after)); err != nil {
		t.Fatalf("%s, all blocks: Check = %v, want nil (ADR 0064 §13, test 25)\n%s", what, err, k.text())
	}
	turn := n.cases
	n.cases++
	if turn%gridTestEvery != 0 {
		return
	}
	k.spoil(t, n.pool, turn/gridTestEvery, func(fault string, next Root, list []Block) {
		t.Helper()
		n.faults++
		if err := call(next, list); err != ErrMismatch {
			t.Fatalf("%s, %s: Check = %v, want ErrMismatch (ADR 0064 §13, test 26)\n%s", what, fault, err, k.text())
		}
	})
}

// spoil calls refuse with each faulty result of k. Each is wrong by the way in
// which it is made. turn chooses the places.
func (k *gridTestChecked) spoil(t *testing.T, pool *gridTestPool, turn int, refuse func(fault string, next Root, list []Block)) {
	t.Helper()
	slot, n := k.cut.slot, k.file.slots()
	length := func(i uint64) uint64 { return min(slot, k.file.size-i*slot) }
	built, isBuilt := gridTestBuilt(k.cut, k.old.size, k.e)

	// The tree of a file with other bytes.
	wrong := func(fault string, f gridTestFile) {
		if gridTestEqual(f, k.file) {
			return
		}
		tr := gridTestBuild(t, k.cut, k.blocks, f)
		refuse(fault+", the shortest list", tr.root, gridTestList(k.cut, k.before, k.e, tr, f))
		refuse(fault+", all blocks", tr.root, gridTestWhole(tr))
	}
	for i, ch := range k.e.Chunks {
		e := k.e
		e.Chunks = slices.Delete(slices.Clone(k.e.Chunks), i, i+1)
		wrong(fmt.Sprintf("the chunk of slot %d is forgotten", ch.Index), gridTestEdited(k.cut, k.old, e))
		for d := range n {
			to := (uint64(turn) + d) % n
			if gridTestGives(k.e, to) || length(to) != uint64(len(ch.Data)) {
				continue
			}
			e.Chunks = append(e.Chunks, Chunk{Index: to, Data: ch.Data})
			wrong(fmt.Sprintf("the chunk of slot %d is in slot %d", ch.Index, to), gridTestEdited(k.cut, k.old, e))
			break
		}
	}
	var kept, gone []uint64
	for i := range n {
		switch {
		case gridTestGives(k.e, i) || isBuilt && i == built:
		case i*slot < k.e.Keep:
			kept = append(kept, i)
		default:
			gone = append(gone, i)
		}
	}
	if len(kept) > 0 {
		i := kept[turn%len(kept)]
		p := pool.data(length(i))
		if turn%2 == 0 && !gridTestZero(k.file.slot(i)) {
			p = nil
		}
		wrong(fmt.Sprintf("slot %d before Keep is changed", i), gridTestWith(k.file, i, p))
	}
	if len(gone) > 0 {
		i := gone[turn%len(gone)]
		p := pool.data(length(i))
		if i < k.old.slots() {
			if old := k.old.slot(i); uint64(len(old)) >= length(i) && !gridTestZero(old[:length(i)]) {
				p = old[:length(i)]
			}
		}
		wrong(fmt.Sprintf("slot %d after Keep has data", i), gridTestWith(k.file, i, p))
	}
	if isBuilt {
		for _, at := range []uint64{k.e.Keep%slot - 1, k.e.Keep % slot} {
			if at >= length(built) {
				continue
			}
			p := make([]byte, length(built))
			copy(p, k.file.slot(built))
			p[at] ^= 1
			wrong(fmt.Sprintf("byte %d of the built slot is changed", at), gridTestWith(k.file, built, p))
		}
	}

	// The root.
	root := k.after.root
	alter := func(fault string, edit func(r *Root)) {
		next := root
		edit(&next)
		refuse(fault, next, k.list)
	}
	alter("another Used", func(r *Root) {
		if r.Used == 0 {
			r.Used = 2
		}
		r.Used--
	})
	alter("another Name", func(r *Root) { r.Name[31] ^= 1 })
	alter("Depth is one more", func(r *Root) { r.Depth++ })
	alter("Size is one more", func(r *Root) { r.Size++ })
	if root.Depth > 0 {
		alter("Depth is one less", func(r *Root) { r.Depth-- })
	}
	if root.Size > 0 {
		alter("Size is one less", func(r *Root) { r.Size-- })
	}

	// The list of an Edit that changes nothing is not looked at.
	if k.e.Keep > 0 && k.e.Keep == k.old.size && k.e.Size == k.old.size && len(k.e.Chunks) == 0 {
		return
	}
	var own block.Ref
	if isBuilt {
		own = gridTestRef(k.cut.leaf, k.file.slot(built))
	}
	for i, b := range k.list {
		if b.Ref != own {
			refuse(fmt.Sprintf("block %d of the list is left out", i), root, slices.Delete(slices.Clone(k.list), i, i+1))
		}
		refuse(fmt.Sprintf("block %d of the list is there twice", i), root, slices.Concat(k.list, k.list[i:i+1]))
		list := slices.Clone(k.list)
		list[i].Plaintext = slices.Clone(b.Plaintext)
		at := turn % len(b.Plaintext)
		list[i].Plaintext[at] ^= 1
		refuse(fmt.Sprintf("byte %d of block %d of the list is changed", at, i), root, list)
	}
	if next, list, ok := k.falseUsed(t, turn); ok {
		refuse("the used of an entry is one less", next, list)
	}
}

// falseUsed makes the used of one entry above level 0 one less. All nodes above
// it are encoded again, so everything else agrees. It returns false if the tree
// has no such entry.
func (k *gridTestChecked) falseUsed(t *testing.T, turn int) (Root, []Block, bool) {
	t.Helper()
	type place struct{ node, entry int }
	nodes := k.after.nodes

	// Each named entry above level 0 is the next node of the level below.
	above := make([]place, len(nodes))
	var all []place
	next := 1
	for i, m := range nodes {
		if m.level == 0 {
			break
		}
		for j, e := range m.entries {
			if e.Name == (seal.Name{}) {
				continue
			}
			above[next] = place{i, j}
			next++
			if e.Child.Used > 1 {
				all = append(all, place{i, j})
			}
		}
	}
	if len(all) == 0 {
		return Root{}, nil, false
	}

	at := all[turn%len(all)]
	entry := nodes[at.node].entries[at.entry]
	entry.Child.Used--
	b := gridTestNewBlocks(t)
	list := gridTestWhole(k.after)
	for {
		m := nodes[at.node]
		entries := slices.Clone(m.entries)
		entries[at.entry] = entry
		entry = gridTestNode(t, k.cut.grid, b, m.level, entries...)
		ref := gridTestNodeRef(entry)
		list = append(list, Block{Ref: ref, Plaintext: b.blocks[ref]})
		if at.node == 0 {
			return gridTestRoot(m.level, entry), list, true
		}
		at = above[at.node]
	}
}

// TestCheckEverySmallEdit covers ADR 0064 §13, tests 25 and 26, on the grid of
// threes: every old file of 1 to 3 slots of the kinds of gridTestPool, with every
// cut at a slot or 100 bytes after it, three new sizes, and at most one chunk.
func TestCheckEverySmallEdit(t *testing.T) {
	const slot = 4096
	c := gridTestDataCut(t, slot, gridTestSmall[0])
	n := &gridTestTally{pool: gridTestNewPool()}
	patterns := 1
	for slots := uint64(1); slots <= 3; slots++ {
		patterns *= 3
		for _, last := range []uint64{slot, 100} {
			size := (slots-1)*slot + last
			for pattern := range patterns {
				content := make([][]byte, slots)
				rest := pattern
				for i := range content {
					content[i] = n.pool.kind(rest%3, min(slot, size-uint64(i)*slot))
					rest /= 3
				}
				old := gridTestOf(c, size, content)
				before := gridTestBuild(t, c, gridTestNewBlocks(t), old)

				keeps := []uint64{size}
				for i := range slots {
					for _, keep := range []uint64{i * slot, i*slot + 100} {
						if keep < size {
							keeps = append(keeps, keep)
						}
					}
				}
				for _, keep := range keeps {
					sizes := []uint64{keep, size, 6*slot - 50}
					slices.Sort(sizes)
					for _, size := range slices.Compact(sizes) {
						n.judge(t, "no chunk", gridTestEditOf(t, c, old, before, Edit{keep, size, nil}))
						for i := range (size + slot - 1) / slot {
							length := min(slot, size-i*slot)
							for _, data := range [][]byte{n.pool.data(length), n.pool.zeros[:length]} {
								n.judge(t, "one chunk", gridTestEditOf(t, c, old, before, Edit{keep, size, []Chunk{{i, data}}}))
							}
						}
					}
				}
			}
		}
	}
	t.Logf("%d right results and %d faulty ones", n.cases, n.faults)
}

// TestCheckRandom covers ADR 0064 §13, tests 25 and 26, on the three small grids:
// random old files of 4 to 24 slots, random cuts and new sizes, and up to 3
// chunks.
func TestCheckRandom(t *testing.T) {
	const slot = 4096
	r := rand.New(rand.NewPCG(gridTestCheckSeed, 0))
	var cuts []gridTestCut
	for _, g := range gridTestSmall {
		cuts = append(cuts, gridTestDataCut(t, slot, g))
	}
	n := &gridTestTally{pool: gridTestNewPool()}

	// end is a place in slot i - 1: its end, inside it, or one byte before its end.
	end := func(i int) uint64 {
		at := uint64(i) * slot
		switch r.IntN(3) {
		case 0:
			return at
		case 1:
			return at - 1
		}
		return at - 1 - uint64(r.IntN(slot-1))
	}
	for i := range gridTestRandomCases {
		c := cuts[i%len(cuts)]
		slots := 4 + r.IntN(21)
		size := end(slots)
		content := make([][]byte, slots)
		for i := range content {
			kind := []int{0, 0, 1, 1, 2}[r.IntN(5)]
			content[i] = n.pool.kind(kind, min(slot, size-uint64(i)*slot))
		}

		e := Edit{Keep: size}
		switch r.IntN(16) {
		case 0:
			e.Keep = 0
		case 1, 2, 3, 4:
		default:
			e.Keep = min(size, end(1+r.IntN(slots)))
		}
		switch r.IntN(3) {
		case 0:
			e.Size = e.Keep
		case 1:
			e.Size = size
		default:
			e.Size = max(e.Keep, end(1+r.IntN(24)))
		}
		if after := int((e.Size + slot - 1) / slot); after > 0 {
			indexes := make([]int, r.IntN(4))
			for i := range indexes {
				indexes[i] = r.IntN(after)
			}
			slices.Sort(indexes)
			for _, i := range slices.Compact(indexes) {
				length := min(slot, e.Size-uint64(i)*slot)
				data := n.pool.kind(r.IntN(3), length)
				if data == nil {
					data = n.pool.zeros[:length]
				}
				e.Chunks = append(e.Chunks, Chunk{Index: uint64(i), Data: data})
			}
		}
		n.judge(t, fmt.Sprintf("seed %d, case %d", gridTestCheckSeed, i), gridTestEdit(t, c, gridTestOf(c, size, content), e))
	}
	t.Logf("seed %d: %d right results and %d faulty ones", gridTestCheckSeed, n.cases, n.faults)
}
