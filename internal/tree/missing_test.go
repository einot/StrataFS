package tree

// Tests of Missing, part P4a of ADR 0068: of §14 the test 2 for one file, and the rules
// of §3 for the tree of a file. The shape of a tree is that of ADR 0064 §2, and what a
// splice needs is in ADR 0064 §6 and §7. The right trees come from the canonical builder.

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"maps"
	"math/rand/v2"
	"slices"
	"strings"
	"sync"
	"testing"

	"strata/internal/block"
	"strata/internal/seal"
)

const (
	// missTestSeed is the seed of all random choices of this file.
	missTestSeed = 68002

	// The histories of TestMissingHeldIsEnough: for each small grid, for the real grid, and
	// for the inode file.
	missTestSmallHistories = 300
	missTestRealHistories  = 12
	missTestInodeHistories = 40

	// The histories of TestMissingTwoSets, for each small grid.
	missTestSetHistories = 150

	// The histories of TestMissingAtTheLimits, for each of its 7 grids.
	missTestLimitHistories = 2150

	// missTestPoints is the number of points in a history, and missTestSteps the largest
	// number of steps before one.
	missTestPoints = 3
	missTestSteps  = 5
)

// missTestFour is the grid of the cases that were worked out by hand. A file of up to 64
// slots always fits in its 3 levels.
var missTestFour = grid{base: 4, leafMax: 4, upperMax: 4, depthMax: 3}

// The cases that TestMissingHeldIsEnough must meet.
const (
	missTestSeveral   = "several zero chunks in one range"
	missTestTwoLevels = "a join at two levels"
	missTestOneEntry  = "a join of a node with one entry"
	missTestCutJoins  = "a cut that joins"
	missTestInline    = "a cut to an inline size"
	missTestGrowth    = "growth after a cut"
	missTestInHole    = "data in a hole"
	missTestAfterZero = "new data after a truncate to 0"
	missTestBeside    = "a join below a node with one entry, and another place beside it"
)

var missTestCases = []string{missTestSeveral, missTestTwoLevels, missTestOneEntry, missTestCutJoins, missTestInline, missTestGrowth,
	missTestInHole, missTestAfterZero, missTestBeside}

// missTestNever is the Blocks of the Trees whose Missing is called. Missing calls neither
// method.
type missTestNever struct{ t *testing.T }

func (n missTestNever) Name(k seal.Kind, _ []byte) (block.Ref, error) {
	n.t.Errorf("Missing calls Name for a block of kind %v, want never (ADR 0068 §3)", k)
	return block.Ref{}, errors.New("a call of Name")
}

func (n missTestNever) Fetch(_ context.Context, r block.Ref) ([]byte, error) {
	n.t.Errorf("Missing calls Fetch for %v, want never (ADR 0068 §3)", r)
	return nil, errors.New("a call of Fetch")
}

// missTestStore is the Blocks of a point. It has only the held blocks, and notes each
// fetch of another one.
type missTestStore struct {
	q     *gridTestQuick
	mu    sync.Mutex
	held  map[block.Ref][]byte
	lacks []block.Ref
}

func (s *missTestStore) Name(k seal.Kind, p []byte) (block.Ref, error) {
	return s.q.Name(k, p)
}

func (s *missTestStore) Fetch(_ context.Context, r block.Ref) ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, ok := s.held[r]
	if !ok {
		s.lacks = append(s.lacks, r)
		return nil, &block.Error{Op: "fetch", Ref: r, Err: fmt.Errorf("%w: not held", block.ErrMissing)}
	}
	return p, nil
}

// give makes held the only blocks that the store has.
func (s *missTestStore) give(held map[block.Ref][]byte) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.held, s.lacks = held, nil
}

// lacked are the fetches of blocks that are not held.
func (s *missTestStore) lacked() []block.Ref {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.lacks)
}

// missTestBench has what all files of one layout share.
type missTestBench struct {
	c    gridTestCut
	pool *gridTestPool

	// late is a slot whose first half is zeros. After a cut there it is a hole.
	late []byte
	q    *gridTestQuick

	// Missing is called on looks, and Splice and Check on points, which reads from store.
	looks  *Trees
	points *Trees
	store  *missTestStore
}

func missTestNewBench(t *testing.T, c gridTestCut) *missTestBench {
	t.Helper()
	chunks := uint64(64)
	if c.slot > 4096 {
		chunks = 16
	}
	pool := &gridTestPool{zeros: make([]byte, c.slot)}
	for i := range chunks {
		pool.full = append(pool.full, gridTestBytes(1000+i, int(c.slot)))
	}
	late := gridTestBytes(999, int(c.slot))
	clear(late[:c.slot/2])
	b := &missTestBench{c: c, pool: pool, late: late}
	b.q = &gridTestQuick{blocks: make(map[block.Ref][]byte), names: make(map[gridTestSlice]block.Ref)}
	b.store = &missTestStore{q: b.q}
	b.looks = gridTestTrees(t, c, missTestNever{t})
	b.points = gridTestTrees(t, c, b.store)
	return b
}

// slots is the number of slots of a file of size bytes.
func (b *missTestBench) slots(size uint64) uint64 {
	return (size + b.c.slot - 1) / b.c.slot
}

// data gives n bytes of a chunk. In one of 12 the first half of the slot is zeros.
func (b *missTestBench) data(r *rand.Rand, n uint64) []byte {
	if r.IntN(12) == 0 {
		return b.late[:n]
	}
	return b.pool.data(n)
}

// file is a file of size bytes with data in the slots of runs. Slot i has the chunk i mod n
// of the pool, which has n chunks: 64 for slots of 4096 bytes and 16 for longer ones, and
// more if a test adds some. So two slots with data have the same bytes only if they are a
// multiple of n apart.
func (b *missTestBench) file(size uint64, runs ...Run) gridTestFile {
	slots := make([][]byte, b.slots(size))
	for _, r := range runs {
		for i := r.First; i < r.End; i++ {
			full := b.pool.full[i%uint64(len(b.pool.full))]
			slots[i] = full[:min(b.c.slot, size-i*b.c.slot)]
		}
	}
	return gridTestOf(b.c, size, slots)
}

// start is a random file of up to limit slots. It is made of parts of data, holes, holes
// after one chunk, random slots, and every second slot.
func (b *missTestBench) start(r *rand.Rand, limit uint64) gridTestFile {
	slot := b.c.slot
	n := 1 + r.Uint64N(limit)
	size := n * slot
	switch r.IntN(30) {
	case 0:
		n, size = 1, 1+r.Uint64N(InlineSize)
	case 1, 2, 3, 4, 5, 6, 7, 8, 9:
		size -= 1 + r.Uint64N(slot-1)
	}
	slots := make([][]byte, n)
	for first := uint64(0); first < n; {
		length := uint64(b.c.grid.base) << r.IntN(4)
		kind, stop := r.IntN(6), r.Uint64N(length)
		for i := range min(length, n-first) {
			data := false
			switch kind {
			case 0, 1:
				data = true
			case 2:
				data = i == 0
			case 3:
				data = r.IntN(2) == 0
			case 4:
				data = i%2 == 0 && i < stop
			}
			if !data {
				continue
			}
			if p := b.data(r, min(slot, size-(first+i)*slot)); !gridTestZero(p) {
				slots[first+i] = p
			}
		}
		first += length
	}
	return gridTestOf(b.c, size, slots)
}

// missTestPlace is where a block of an old tree is. A leaf is at level -1. If the block is
// at several places, many is true, and off is that of the first.
type missTestPlace struct {
	level int
	off   uint64
	many  bool
}

// missTestOld is a stored file. A hole in it is a nil slot.
type missTestOld struct {
	b      *missTestBench
	file   gridTestFile
	tree   gridTestTree
	stored map[block.Ref][]byte
	places map[block.Ref]missTestPlace
}

func (b *missTestBench) old(t *testing.T, f gridTestFile) *missTestOld {
	t.Helper()
	return b.built(f, gridTestBuild(t, b.c, b.q, f))
}

// built is old for a tree that was built before.
func (b *missTestBench) built(f gridTestFile, tr gridTestTree) *missTestOld {
	o := &missTestOld{b: b, file: f, tree: tr, stored: make(map[block.Ref][]byte), places: make(map[block.Ref]missTestPlace)}
	for _, s := range tr.blocks {
		o.stored[s.ref] = s.plaintext
	}
	add := func(r block.Ref, level int, off uint64) {
		at, ok := o.places[r]
		if !ok {
			at = missTestPlace{level: level, off: off}
		}
		at.many = ok
		o.places[r] = at
	}
	for _, m := range tr.nodes {
		add(m.ref, m.level, m.off)
	}
	if !b.c.inlined(f.size) {
		for i := range f.slots() {
			if p := f.slot(i); p != nil {
				add(b.q.ref(b.c.leaf, p), -1, i*b.c.slot)
			}
		}
	}
	return o
}

func (o *missTestOld) fetch(r block.Ref) []byte {
	return o.stored[r]
}

// at are the Refs of these nodes.
func (o *missTestOld) at(t *testing.T, places ...gridTestPlaced) []block.Ref {
	t.Helper()
	k := &gridTestChecked{cut: o.b.c, old: o.file, before: o.tree}
	return k.nodesAt(t, places...)
}

// text says where these blocks are.
func (o *missTestOld) text(refs []block.Ref) string {
	var words []string
	for _, r := range refs {
		at, ok := o.places[r]
		if !ok {
			words = append(words, fmt.Sprintf("%v, which is not in the old tree", r))
			continue
		}
		words = append(words, fmt.Sprintf("the block of level %d at slot %d", at.level, at.off/o.b.c.slot))
	}
	if len(words) == 0 {
		return "nothing"
	}
	return strings.Join(words, ", ")
}

// ways are the old nodes on the way to each place of p, from the top level down.
func (o *missTestOld) ways(p Pending) []gridTestMade {
	if p.Keep == 0 {
		return nil
	}
	keepEnd := o.b.slots(p.Keep)
	var spots []Run
	for _, r := range p.Runs {
		if r.First < keepEnd {
			spots = append(spots, Run{r.First, min(r.End, keepEnd)})
		}
	}
	if p.Size > p.Keep || p.Keep < o.file.size {
		spots = append(spots, Run{keepEnd - 1, keepEnd})
	}
	var ways []gridTestMade
	for _, m := range o.tree.nodes {
		first, end := m.off/o.b.c.slot, o.b.slots(m.off+m.span)
		if slices.ContainsFunc(spots, func(r Run) bool { return r.First < end && first < r.End }) {
			ways = append(ways, m)
		}
	}
	return ways
}

// ordered checks what the calls for p named: no leaf unless p asks for it, no block that
// begins at Keep or later, and each call from the top level down and then by place.
func (o *missTestOld) ordered(rounds [][]block.Ref, p Pending) error {
	for call, need := range rounds {
		level, off := 256, uint64(0)
		for _, r := range need {
			if r.Kind != seal.KindIndirect && !p.Leaves {
				return fmt.Errorf("call %d names the leaf %v, want no leaf", call, r)
			}
			at := o.places[r]
			if at.level > level {
				return fmt.Errorf("call %d names %s, want the higher levels first", call, o.text(need))
			}
			if at.level < level {
				level, off = at.level, 0
			}
			if at.many {
				continue
			}
			if at.off < off {
				return fmt.Errorf("call %d names %s, want each level in the order of the file", call, o.text(need))
			}
			off = at.off
			if at.off >= p.Keep {
				return fmt.Errorf("call %d names %s, and Keep is %d, want no block that begins there or later", call, o.text(need), p.Keep)
			}
		}
	}
	return nil
}

// missTestHeld is a block that the caller of Missing has.
type missTestHeld struct {
	p      []byte
	judged bool
}

// missTestLoop calls Missing until it names nothing, as a step does (ADR 0068 §3). It puts
// what each call names into held. rounds has what each call named, and asked the blocks for
// which the last call asked held.
func missTestLoop(trees *Trees, old Root, p Pending, held map[block.Ref]*missTestHeld,
	fetch func(r block.Ref) []byte) (rounds [][]block.Ref, asked map[block.Ref]bool, err error) {
	most := 4 * (int(old.Depth) + 2)
	for {
		asked = make(map[block.Ref]bool)
		need, fault := trees.Missing(old, p, func(r block.Ref) ([]byte, bool) {
			asked[r] = true
			if h := held[r]; h != nil {
				return h.p, h.judged
			}
			return nil, false
		})
		if fault != nil {
			return rounds, asked, fault
		}
		for r := range asked {
			if h := held[r]; h != nil {
				h.judged = true
			}
		}
		if len(need) == 0 {
			return rounds, asked, nil
		}
		rounds = append(rounds, need)
		if len(rounds) > most {
			return rounds, asked, fmt.Errorf("%d calls each named a block, want at most %d for a depth of %d", len(rounds), most, old.Depth)
		}
		for _, r := range need {
			if held[r] != nil {
				return rounds, asked, fmt.Errorf("Missing names %v, which is held or is named twice", r)
			}
			if !asked[r] {
				return rounds, asked, fmt.Errorf("Missing names %v, and did not ask held for it", r)
			}
			b := fetch(r)
			if b == nil {
				return rounds, asked, fmt.Errorf("Missing names %v, which is no block of the old tree", r)
			}
			held[r] = &missTestHeld{p: slices.Clone(b)}
		}
	}
}

// names checks that the calls for p name exactly these nodes, and that each of them is
// asked for, also when all are held.
func (o *missTestOld) names(t *testing.T, what string, p Pending, want ...gridTestPlaced) {
	t.Helper()
	refs := o.at(t, want...)
	held := make(map[block.Ref]*missTestHeld)
	for _, form := range []string{"nothing is held at first", "all is held"} {
		rounds, asked, err := missTestLoop(o.b.looks, o.tree.root, p, held, o.fetch)
		if err == nil {
			err = o.ordered(rounds, p)
		}
		if err != nil {
			t.Errorf("%s, %s: %v (ADR 0068 §3)", what, form, err)
			return
		}
		if form == "all is held" {
			if len(rounds) != 0 {
				t.Errorf("%s, %s: Missing names %s, want nothing (ADR 0068 §3)", what, form, o.text(slices.Concat(rounds...)))
			}
		} else if got := slices.Concat(rounds...); !maps.Equal(gridTestCounts(got), gridTestCounts(refs)) {
			t.Errorf("%s: Missing names %s, want %s (ADR 0068 §3)", what, o.text(got), o.text(refs))
			return
		}
		for _, r := range refs {
			if !asked[r] {
				t.Errorf("%s, %s: Missing does not ask held for %s (ADR 0068 §3)", what, form, o.text([]block.Ref{r}))
			}
		}
	}
}

// missTestZeros is a Zeros for zero chunks in the slots of runs.
func missTestZeros(runs ...Run) func(first, end uint64) uint64 {
	return func(first, end uint64) uint64 {
		n := uint64(0)
		for _, r := range runs {
			if from, to := max(first, r.First), min(end, r.End); from < to {
				n += to - from
			}
		}
		return n
	}
}

// missTestRuns are the runs of these slots, which are in order. If single is true, each
// slot is a run of its own.
func missTestRuns(slots []uint64, single bool) []Run {
	var runs []Run
	for _, i := range slots {
		if n := len(runs); n > 0 && !single && runs[n-1].End == i {
			runs[n-1].End++
			continue
		}
		runs = append(runs, Run{i, i + 1})
	}
	return runs
}

// missTestPuts are chunks in the slots of runs: zeros if zero is true, and else data.
func missTestPuts(zero bool, runs ...Run) map[uint64]bool {
	puts := make(map[uint64]bool)
	for _, r := range runs {
		for i := r.First; i < r.End; i++ {
			puts[i] = zero
		}
	}
	return puts
}

// missTestWords writes the runs of equal words: "0-3 data, 4 hole".
func missTestWords(slots []uint64, word func(i uint64) string) string {
	var words []string
	for from := 0; from < len(slots); {
		to := from + 1
		for to < len(slots) && slots[to] == slots[to-1]+1 && word(slots[to]) == word(slots[from]) {
			to++
		}
		if to == from+1 {
			words = append(words, fmt.Sprintf("%d %s", slots[from], word(slots[from])))
		} else {
			words = append(words, fmt.Sprintf("%d-%d %s", slots[from], slots[to-1], word(slots[from])))
		}
		from = to
	}
	if len(words) == 0 {
		return "none"
	}
	return strings.Join(words, ", ")
}

// missTestChunk is a changed chunk.
type missTestChunk struct {
	p    []byte
	zero bool
}

// missTestStep is a step by hand: a cut to lowest, growth to size, and then chunks. In
// puts, true stands for zeros and false for data.
type missTestStep struct {
	what   string
	lowest uint64
	size   uint64
	puts   map[uint64]bool
}

// missTestRun is a file that changes step by step, with a point after some steps.
type missTestRun struct {
	*missTestOld
	r     *rand.Rand
	name  string
	limit uint64

	// What the steps since the stored root changed: the lowest size, the size, and the
	// chunks, whole and with their length in the file.
	keep   uint64
	size   uint64
	chunks map[uint64]missTestChunk

	// held has every block that a call of Missing named since the stored root. asked has
	// those for which the last call of a step asked.
	held  map[block.Ref]*missTestHeld
	asked map[block.Ref]bool
	steps []string

	// loose makes Zeros give one too many.
	loose bool

	// sets is true for a history of two sets. A point then has only the blocks of asked.
	// since has the slots that changed after the seal, and sealed what the sealed set joins.
	sets   bool
	since  map[uint64]bool
	sealed []block.Ref
}

func (b *missTestBench) run(t *testing.T, name string, r *rand.Rand, limit uint64, f gridTestFile) *missTestRun {
	t.Helper()
	h := &missTestRun{r: r, name: name, limit: limit}
	h.move(b.old(t, f))
	return h
}

// move makes o the stored file. Nothing is changed and nothing is held then.
func (h *missTestRun) move(o *missTestOld) {
	h.missTestOld = o
	h.keep, h.size = o.file.size, o.file.size
	h.chunks = make(map[uint64]missTestChunk)
	h.held = make(map[block.Ref]*missTestHeld)
	h.asked = make(map[block.Ref]bool)
	h.steps, h.since, h.sealed = nil, nil, nil
}

// fail ends the test with all that is needed to work the case out by hand.
func (h *missTestRun) fail(t *testing.T, format string, args ...any) {
	t.Helper()
	word := func(i uint64) string {
		p := h.file.slot(i)
		switch {
		case p == nil:
			return "hole"
		case p[0] == 0:
			return "data that begins with zeros"
		}
		return "data"
	}
	t.Fatalf("%s (ADR 0068 §3, §14 test 2)\n%s, seed %d\nthe grid is %+v with slots of %d bytes\nthe old file has %d bytes and the slots: %s\n"+
		"the steps:\n%s", fmt.Sprintf(format, args...), h.name, missTestSeed, h.b.c.grid, h.b.c.slot, h.file.size,
		missTestWords(gridTestFrom(0, h.file.slots()), word), strings.Join(h.steps, "\n"))
}

// now has the bytes of slot i before the next step, or nil for a hole of the old file.
func (h *missTestRun) now(i uint64) []byte {
	if ch, ok := h.chunks[i]; ok {
		return ch.p
	}
	if i*h.b.c.slot < h.keep {
		return h.file.slot(i)
	}
	return nil
}

// step cuts the file to lowest, lets it grow to size, and puts chunks. A slot that a cut
// divides is changed, and so is a last one that becomes longer. If it is a hole of the old
// file, that is so only in one half of the cases. Then step gets the old blocks, and only
// after that it changes the file.
func (h *missTestRun) step(t *testing.T, s missTestStep) {
	t.Helper()
	slot := h.b.c.slot
	next := maps.Clone(h.chunks)
	changed := make(map[uint64]bool)
	put := func(i uint64, p []byte) {
		next[i] = missTestChunk{p: p, zero: gridTestZero(p)}
		changed[i] = true
	}
	end := h.b.slots(s.lowest)
	maps.DeleteFunc(next, func(i uint64, _ missTestChunk) bool { return i >= end })
	if in := s.lowest % slot; in != 0 && (s.lowest < h.size || s.size > s.lowest) {
		i := s.lowest / slot
		p, n := h.now(i), min(slot, s.size-i*slot)
		switch {
		case p == nil:
			if h.r.IntN(2) == 0 {
				put(i, h.b.pool.zeros[:n])
			}
		case n == in:
			put(i, p[:n])
		default:
			longer := make([]byte, n)
			copy(longer, p[:in])
			put(i, longer)
		}
	}
	for _, i := range slices.Sorted(maps.Keys(s.puts)) {
		n := min(slot, s.size-i*slot)
		if s.puts[i] {
			put(i, h.b.pool.zeros[:n])
		} else {
			put(i, h.b.data(h.r, n))
		}
	}

	var zeros []uint64
	for _, i := range slices.Sorted(maps.Keys(next)) {
		if next[i].zero {
			zeros = append(zeros, i)
		}
	}
	slots := slices.Sorted(maps.Keys(changed))
	p := Pending{Keep: min(h.keep, s.lowest), Size: s.size, Runs: missTestRuns(slots, h.r.IntN(4) == 0)}
	p.Leaves = h.b.c.leaf == seal.KindInodeFile
	if len(zeros) > 0 || h.r.IntN(2) == 0 {
		loose := h.loose
		p.Zeros = func(first, end uint64) uint64 {
			if first >= end {
				return 0
			}
			from, _ := slices.BinarySearch(zeros, first)
			to, _ := slices.BinarySearch(zeros, end)
			n := uint64(to - from)
			if loose && n > 0 {
				n = min(n+1, end-first)
			}
			return n
		}
	}
	h.steps = append(h.steps, fmt.Sprintf("  %s: the lowest size is now %d, the size %d, and the changed slots: %s", s.what, p.Keep, p.Size,
		missTestWords(slots, func(i uint64) string {
			if next[i].zero {
				return "zeros"
			}
			return "data"
		})))

	rounds, asked, err := missTestLoop(h.b.looks, h.tree.root, p, h.held, h.fetch)
	if err == nil {
		err = h.ordered(rounds, p)
	}
	if err != nil {
		h.fail(t, "at the last step: %v", err)
	}
	for _, m := range h.ways(p) {
		if !asked[m.ref] {
			h.fail(t, "at the last step Missing does not ask held for %s, which is on the way to a place", h.text([]block.Ref{m.ref}))
		}
	}
	if p.Leaves {
		for _, i := range slots {
			if i*slot >= p.Keep || h.file.slot(i) == nil {
				continue
			}
			if r := h.b.q.ref(h.b.c.leaf, h.file.slot(i)); !asked[r] {
				h.fail(t, "at the last step Missing does not ask held for the old leaf of slot %d", i)
			}
		}
	}

	h.keep, h.size, h.chunks = p.Keep, p.Size, next
	maps.Copy(h.asked, asked)
	if h.since != nil {
		maps.Copy(h.since, changed)
	}
}

// end is a size whose last slot is n - 1.
func (h *missTestRun) end(n uint64) uint64 {
	slot := h.b.c.slot
	switch h.r.IntN(4) {
	case 0:
		return n*slot - 1
	case 1:
		return n*slot - 1 - h.r.Uint64N(slot-1)
	}
	return n * slot
}

// random does a random step.
func (h *missTestRun) random(t *testing.T) {
	t.Helper()
	r, base, n := h.r, uint64(h.b.c.grid.base), h.b.slots(h.size)
	kind := r.IntN(40)
	switch {
	case h.size > 1 && kind == 0:
		h.step(t, missTestStep{what: "a truncate to 0"})
	case h.size > 1 && kind == 1:
		to := 1 + r.Uint64N(min(InlineSize, h.size-1))
		h.step(t, missTestStep{what: "a cut to a few bytes", lowest: to, size: to})
	case h.size > 1 && kind < 9:
		low := uint64(0)
		if r.IntN(2) == 0 {
			low = n / 2
		}
		to := min(h.size-1, h.end(low+1+r.Uint64N(n-low)))
		h.step(t, missTestStep{what: "a cut", lowest: to, size: to})
	case kind < 13 && n < h.limit:
		h.step(t, missTestStep{what: "growth", lowest: h.size, size: max(h.size, h.end(n+1+r.Uint64N(h.limit-n)))})
	case h.size == 0 || kind < 21:
		reach := n
		if n == 0 || r.IntN(3) == 0 {
			reach = min(h.limit, n+1+r.Uint64N(base+1))
		}
		puts, last := make(map[uint64]bool), uint64(0)
		for range 1 + r.IntN(3) {
			first := r.Uint64N(reach)
			for i := first; i < min(reach, first+1+r.Uint64N(3)); i++ {
				puts[i] = false
				last = max(last, i)
			}
		}
		size := h.size
		if last >= n {
			size = max(size, h.end(last+1))
		}
		h.step(t, missTestStep{what: "data", lowest: h.size, size: size, puts: puts})
	default:
		puts := make(map[uint64]bool)
		for range 1 + r.IntN(2) {
			length := base << r.IntN(3)
			first := r.Uint64N(n)/length*length + r.Uint64N(2)
			for i := first; i < min(n, first+1+r.Uint64N(length)); i++ {
				puts[i] = true
			}
		}
		if r.IntN(4) == 0 {
			puts[r.Uint64N(n)] = false
		}
		h.step(t, missTestStep{what: "zeros", lowest: h.size, size: h.size, puts: puts})
	}
}

// point does the splice of all steps since the stored root, and the check of the result,
// with the held blocks alone. The right root is that of the builder. It does not move the
// file on, so the point can also be one that failed.
func (h *missTestRun) point(t *testing.T) *gridTestChecked {
	t.Helper()
	ctx := context.Background()
	slot := h.b.c.slot
	e := Edit{Keep: h.keep, Size: h.size}
	for _, i := range slices.Sorted(maps.Keys(h.chunks)) {
		e.Chunks = append(e.Chunks, Chunk{Index: i, Data: h.chunks[i].p})
	}
	slots := make([][]byte, h.b.slots(h.size))
	for i := range slots {
		at := uint64(i)
		if ch, ok := h.chunks[at]; ok {
			if !ch.zero {
				slots[i] = ch.p
			}
		} else if at*slot < h.keep {
			slots[i] = h.file.slot(at)
		}
	}
	k := &gridTestChecked{cut: h.b.c, old: h.file, before: h.tree, root: h.tree.root, e: e, file: gridTestOf(h.b.c, h.size, slots)}
	k.after = gridTestBuild(t, h.b.c, h.b.q, k.file)

	held := make(map[block.Ref][]byte)
	for r, b := range h.held {
		if !bytes.Equal(b.p, h.stored[r]) {
			h.fail(t, "Missing changed the bytes of %s", h.text([]block.Ref{r}))
		}
		if !h.sets || h.asked[r] {
			held[r] = b.p
		}
	}
	h.b.store.give(held)
	root, list, err := h.b.points.Splice(ctx, k.root, e)
	if lacks := h.b.store.lacked(); len(lacks) > 0 {
		h.fail(t, "at the point Splice fetches %s, and that is not held", h.text(lacks))
	}
	if err != nil || root != k.after.root {
		h.fail(t, "at the point Splice gives %+v and %v, want %+v and nil", root, err, k.after.root)
	}
	err = h.b.points.Check(ctx, k.root, e, root, list)
	if lacks := h.b.store.lacked(); len(lacks) > 0 {
		h.fail(t, "at the point Check fetches %s, and that is not held", h.text(lacks))
	}
	if err != nil {
		h.fail(t, "at the point Check gives %v, want nil", err)
	}
	return k
}

// next does a point that succeeds. The new root is then the old one.
func (h *missTestRun) next(t *testing.T) *gridTestChecked {
	t.Helper()
	k := h.point(t)
	h.move(h.b.built(k.file, k.after))
	return k
}

// missTestLength is the number of slots in the range of the old node m, by ADR 0064 §2, Two
// details that a writer needs.
func missTestLength(k *gridTestChecked, m gridTestMade) uint64 {
	omega := uint64(k.cut.grid.base)
	for omega < k.old.slots() {
		omega *= 2
	}
	first, length := m.off/k.cut.slot, uint64(k.cut.grid.base)
	last := m.off+m.span == k.old.size
	for first%(2*length) == 0 && first+2*length <= omega && (last || length*k.cut.slot < m.span) {
		length *= 2
	}
	return length
}

// missTestCount counts the cases of missTestCases that the point k has.
func missTestCount(b *missTestBench, k *gridTestChecked, seen map[string]int) {
	e, slot := k.e, k.cut.slot
	cut := e.Keep > 0 && e.Keep < k.old.size

	// lost are the slots before Keep whose data became zeros.
	var given, lost []uint64
	inHole, afterZero := false, false
	for _, ch := range e.Chunks {
		zero := k.file.slot(ch.Index) == nil
		afterZero = afterZero || e.Keep == 0 && !zero
		if ch.Index*slot >= e.Keep {
			continue
		}
		given = append(given, ch.Index)
		if hole := k.old.slot(ch.Index) == nil; hole && !zero {
			inHole = true
		} else if !hole && zero {
			lost = append(lost, ch.Index)
		}
	}
	in := func(slots []uint64, first, end uint64) int {
		n := 0
		for _, i := range slots {
			if first <= i && i < end {
				n++
			}
		}
		return n
	}
	several := slices.ContainsFunc(k.after.nodes, func(m gridTestMade) bool {
		return m.level == 0 && in(lost, m.off/slot, b.slots(m.off+m.span)) > 1
	})

	joins := k.ways(b.q.ref).joins
	var joined []gridTestMade
	for _, m := range k.before.nodes {
		if m.off < e.Keep && slices.Contains(joins, m.ref) {
			joined = append(joined, m)
		}
	}
	levels := make(map[int]bool)
	one, beside := false, false
	for _, m := range joined {
		levels[m.level] = true
		if m.level == 0 || len(m.entries) > 1 {
			continue
		}
		one = true
		below := slices.ContainsFunc(joined, func(c gridTestMade) bool { return c.level == m.level-1 && c.off == m.off })
		first, length := m.off/slot, missTestLength(k, m)
		sibling := first + length
		if first/length%2 == 1 {
			sibling = first - length
		}
		leaves := 0
		for _, c := range k.before.nodes {
			if at := c.off / slot; c.level == 0 && sibling <= at && at < sibling+length && in(given, at, b.slots(c.off+c.span)) > 0 {
				leaves++
			}
		}
		beside = beside || below && leaves > 1 && in(lost, sibling, sibling+length) > 0
	}
	for name, met := range map[string]bool{
		missTestSeveral:   several,
		missTestTwoLevels: len(levels) > 1,
		missTestOneEntry:  one,
		missTestCutJoins:  cut && len(joins) > 0,
		missTestInline:    cut && !k.cut.inlined(k.old.size) && k.cut.inlined(e.Size),
		missTestGrowth:    cut && e.Size > e.Keep,
		missTestInHole:    inHole,
		missTestAfterZero: afterZero && k.old.size > 0,
		missTestBeside:    beside,
	} {
		if met {
			seen[name]++
		}
	}
}

// missTestGiven is a history that was made by hand, with a point after its last step.
type missTestGiven struct {
	name  string
	file  gridTestFile
	steps []missTestStep
}

// missTestByHand are the histories by hand on the grid of missTestFour. Slots 0 to 7 of
// the third file are two nodes, and slots 8 to 15 a third one. Its last step joins all three,
// and the zeros of the step before are in another node than those of the last one.
func missTestByHand(b *missTestBench) []missTestGiven {
	s := b.c.slot
	zero := func(size uint64, runs ...Run) missTestStep {
		return missTestStep{what: "zeros", lowest: size, size: size, puts: missTestPuts(true, runs...)}
	}
	data := func(size uint64, runs ...Run) missTestStep {
		return missTestStep{what: "data", lowest: size, size: size, puts: missTestPuts(false, runs...)}
	}
	cut := func(size uint64) missTestStep { return missTestStep{what: "a cut", lowest: size, size: size} }
	grow := func(from, size uint64) missTestStep { return missTestStep{what: "growth", lowest: from, size: size} }
	hidden := b.file(32*s, Run{0, 1}, Run{8, 9}, Run{16, 32})
	halfHole := gridTestWith(b.file(8*s, Run{0, 1}, Run{4, 5}, Run{6, 8}), 6, b.late)
	return []missTestGiven{
		{"a cut to 6 slots, and growth back", b.file(16*s, Run{0, 1}, Run{4, 16}), []missTestStep{cut(6 * s), grow(6*s, 16*s)}},
		{"zeros in 4 slots join over 16", b.file(16*s, Run{0, 1}, Run{8, 13}), []missTestStep{zero(16*s, Run{8, 12})}},
		{"zeros in two nodes, one after the other", b.file(16*s, Run{0, 9}), []missTestStep{zero(16*s, Run{1, 4}), zero(16*s, Run{4, 8})}},
		{"a node with one entry, and a cut to 17", hidden, []missTestStep{cut(17 * s)}},
		{"a node with one entry, and a cut to 20", hidden, []missTestStep{cut(20 * s)}},
		{"a node with one entry, data, and a cut to 18", hidden, []missTestStep{data(32*s, Run{3, 4}), cut(18 * s)}},
		{"a cut that leaves zeros of slot 6", halfHole, []missTestStep{cut(6*s + s/2)}},
		{"a cut that leaves zeros of slot 6, and growth", halfHole, []missTestStep{cut(6*s + s/2), grow(6*s+s/2, 8*s)}},
	}
}

// play does the steps of a history by hand, and its point.
func (h *missTestRun) play(t *testing.T, steps []missTestStep) *gridTestChecked {
	t.Helper()
	for _, s := range steps {
		h.step(t, s)
	}
	return h.next(t)
}

// missTestRandom runs random histories. If sets is true, some steps of each point are
// sealed first, and the point of the sealed set fails.
func missTestRandom(t *testing.T, b *missTestBench, stream uint64, histories int, limit uint64, sets bool,
	each func(h *missTestRun, k *gridTestChecked)) {
	t.Helper()
	for i := range histories {
		id := stream + uint64(i)
		r := rand.New(rand.NewPCG(missTestSeed, id))
		h := b.run(t, fmt.Sprintf("stream %d", id), r, limit, b.start(r, limit))
		h.loose, h.sets = i%8 == 7, sets
		for range missTestPoints {
			if sets {
				for range 1 + r.IntN(missTestSteps) {
					h.random(t)
				}
				h.seal(t)
			}
			for range 1 + r.IntN(missTestSteps) {
				h.random(t)
			}
			k := h.point(t)
			each(h, k)
			h.move(b.built(k.file, k.after))
		}
	}
}

// TestMissingHeldIsEnough covers ADR 0068 §3 and §14, test 2, for one file: the blocks that
// Missing named at the steps are all that Splice and Check fetch at the point.
func TestMissingHeldIsEnough(t *testing.T) {
	seen := make(map[string]int)
	count := func(h *missTestRun, k *gridTestChecked) { missTestCount(h.b, k, seen) }
	for i, g := range slices.Concat(gridTestSmall, []grid{missTestFour}) {
		t.Run(fmt.Sprintf("%+v", g), func(t *testing.T) {
			limit := uint64(96)
			if g == missTestFour {
				limit = 64
			}
			b := missTestNewBench(t, gridTestDataCut(t, 4096, g))
			missTestRandom(t, b, uint64(10000*(i+1)), missTestSmallHistories, limit, false, count)
		})
	}
	t.Run("the inode file", func(t *testing.T) {
		b := missTestNewBench(t, gridTestInodeCut(missTestFour))
		missTestRandom(t, b, 60000, missTestInodeHistories, 24, false, count)
	})
	t.Run("the real grid", func(t *testing.T) {
		b := missTestNewBench(t, gridTestDataCut(t, 4096, gridTestReal))
		missTestRandom(t, b, 70000, missTestRealHistories, 5*1638, false, count)

		// Each half has 820 entries. Together they have 1639, and with zeros in slot 818 they
		// have 1638.
		const size = 3276 * 4096
		h := b.run(t, "two halves", rand.New(rand.NewPCG(missTestSeed, 1)), 3276, b.file(size, Run{0, 819}, Run{2457, 3276}))
		h.play(t, []missTestStep{{what: "zeros", lowest: size, size: size, puts: missTestPuts(true, Run{818, 819})}})
	})
	t.Logf("seed %d, the random histories: %v", missTestSeed, seen)

	t.Run("by hand", func(t *testing.T) {
		b := missTestNewBench(t, gridTestDataCut(t, 4096, missTestFour))
		for _, tc := range missTestByHand(b) {
			h := b.run(t, tc.name, rand.New(rand.NewPCG(missTestSeed, 2)), 64, tc.file)
			count(h, h.play(t, tc.steps))
		}
	})

	// The named cases of ADR 0064 §13, test 31.
	t.Run("the joins of ADR 0064", func(t *testing.T) {
		c := gridTestDataCut(t, 4096, gridTestSmall[0])
		b := missTestNewBench(t, c)
		rows := gridTestJoins(c)
		for _, name := range slices.Sorted(maps.Keys(rows)) {
			old, e := rows[name].old, rows[name].e
			var steps []missTestStep
			if e.Keep < old.size {
				steps = append(steps, missTestStep{what: "a cut", lowest: e.Keep, size: e.Keep})
			}
			if e.Size > e.Keep {
				steps = append(steps, missTestStep{what: "growth", lowest: e.Keep, size: e.Size})
			}

			// Each chunk is a step of its own.
			for _, ch := range e.Chunks {
				puts := map[uint64]bool{ch.Index: gridTestZero(ch.Data)}
				steps = append(steps, missTestStep{what: "a chunk", lowest: e.Size, size: e.Size, puts: puts})
			}
			h := b.run(t, "row "+name, rand.New(rand.NewPCG(missTestSeed, 3)), 96, old)
			count(h, h.play(t, steps))
		}
	})
	for _, name := range missTestCases {
		if seen[name] == 0 {
			t.Errorf("no point had this case: %s (ADR 0068 §14, test 2)", name)
		}
	}
}

// tight is a random file with many ranges that have about as many entries as a node can
// have. It is made by halves, from a range of base × 2^k slots down, with k from 1 to 6.
func (b *missTestBench) tight(r *rand.Rand) gridTestFile {
	slot, base := b.c.slot, uint64(b.c.grid.base)
	data := make([]bool, base<<(1+r.IntN(6)))
	all := func(first, length uint64) {
		for i := range length {
			data[first+i] = true
		}
	}
	var fill func(first, length uint64)
	fill = func(first, length uint64) {
		if length == base {
			switch n := r.IntN(10); {
			case n < 4:
				all(first, length)
			case n < 6:
				data[first] = true
			case n < 7:
				data[first+length-1] = true
			case n < 8:
				// A hole.
			default:
				for i := range length {
					data[first+i] = r.IntN(2) == 0
				}
			}
			return
		}
		switch n := r.IntN(100); {
		case n < 22:
			// A hole.
		case n < 40:
			at := []uint64{first, first + length - 1, first + r.Uint64N(length)}
			data[at[r.IntN(len(at))]] = true
		case n < 45:
			all(first, length)
		default:
			fill(first, length/2)
			fill(first+length/2, length/2)
		}
	}
	fill(0, uint64(len(data)))
	if r.IntN(3) == 0 {
		data = data[:1+r.IntN(len(data))]
	}
	size := uint64(len(data)) * slot
	if r.IntN(4) == 0 {
		size -= 1 + r.Uint64N(slot-1)
	}
	slots := make([][]byte, len(data))
	for i := range slots {
		if data[i] {
			slots[i] = b.pool.data(min(slot, size-uint64(i)*slot))
		}
	}
	return gridTestOf(b.c, size, slots)
}

// nudge does a random step that changes few entries: zeros over a slot with data and
// sometimes over a few slots behind it, a cut, or data in one slot.
func (h *missTestRun) nudge(t *testing.T) {
	t.Helper()
	r, slot, n := h.r, h.b.c.slot, h.b.slots(h.size)
	kind := r.IntN(10)
	if kind < 7 {
		var data []uint64
		for i := range n {
			if h.now(i) != nil && !h.chunks[i].zero {
				data = append(data, i)
			}
		}
		if len(data) > 0 {
			first := data[r.IntN(len(data))]
			end := first + 1
			if r.IntN(3) == 0 {
				end = min(n, end+1+r.Uint64N(uint64(h.b.c.grid.base)-1))
			}
			h.step(t, missTestStep{what: "zeros", lowest: h.size, size: h.size, puts: missTestPuts(true, Run{first, end})})
			return
		}
	}
	if kind == 7 || kind == 8 {
		to := (1 + r.Uint64N(n)) * slot
		if r.IntN(4) == 0 {
			to -= 1 + r.Uint64N(slot-1)
		}
		to = min(to, h.size)
		h.step(t, missTestStep{what: "a cut", lowest: to, size: to})
		return
	}
	first := r.Uint64N(n)
	h.step(t, missTestStep{what: "data", lowest: h.size, size: h.size, puts: missTestPuts(false, Run{first, first + 1})})
}

// TestMissingAtTheLimits covers ADR 0068 §3 and §14, test 2, as TestMissingHeldIsEnough
// does, for files whose ranges have about as many entries as a node can have. There a bound
// that is too high by one leaves a block out. In one half of the histories only the blocks
// for which the steps asked are held.
func TestMissingAtTheLimits(t *testing.T) {
	for i, g := range []grid{
		{3, 3, 3, 16},
		{4, 4, 3, 16},
		{4, 4, 4, 16},
		{2, 2, 2, 16},
		{2, 3, 3, 16},
		{3, 5, 4, 16},
		{5, 5, 4, 16},
	} {
		t.Run(fmt.Sprintf("%+v", g), func(t *testing.T) {
			b := missTestNewBench(t, gridTestDataCut(t, 4096, g))

			// The longest file has 320 slots. With a chunk for each, no two nodes of a file have
			// one name, so a held node never stands for one that was left out.
			for n := uint64(len(b.pool.full)); n < 320; n++ {
				b.pool.full = append(b.pool.full, gridTestBytes(1000+n, 4096))
			}
			for n := range missTestLimitHistories {
				id := uint64(300000 + 10000*i + n)
				r := rand.New(rand.NewPCG(missTestSeed, id))
				h := b.run(t, fmt.Sprintf("stream %d", id), r, 320, b.tight(r))
				h.sets = r.IntN(2) == 0
				for range 1 + r.IntN(4) {
					h.nudge(t)
				}
				h.point(t)
			}
		})
	}
}

// TestMissingFoundBySearch covers ADR 0068 §3, the fifth row: histories that a random search
// found, each with a smaller one that needs a block for the same reason. need is that block.
//
// The first two are on the grid {3, 5, 4, 16}. In the smaller one, slots 24 to 35 are data.
// They have 4 nodes of level 0 with 3 chunks each, so the node of level 1 over slots 24 to
// 35 has 4 entries. The one over slots 0 to 23 has 1 entry, and 5 do not fit. The cut takes
// slot 35. Then slots 30 to 34 have 5 entries, and the last two nodes of level 0 join. So
// level 1 has 1 + 3 entries, which fit, and its node over slot 0 goes. Who still counts the
// two joined nodes as two finds 5. In the large one, the same happens over slots 48 to 95.
//
// The others are on the grid {5, 5, 4, 16}. In the smaller one, the nodes of level 0 have 3
// entries over slots 0 to 9, 5 over slots 10 to 14, and 2 over slots 15 to 19: a hole and
// slot 19. After the cut to 17 slots, the third one has only its hole. The zeros in slot 11
// leave a hole, slot 13 and a hole in the second one. All holes that touch are one, so the
// file is a hole, slot 5, a hole, slot 13 and a hole. These 5 entries fit, and the node over
// slot 0 goes. Who counts 2 entries for the third node finds 6. In the large one, the nodes
// are over slots 0, 80 and 120, with the same numbers of entries.
func TestMissingFoundBySearch(t *testing.T) {
	const slot = 4096
	three, five := grid{3, 5, 4, 16}, grid{5, 5, 4, 16}
	for _, tc := range []struct {
		name  string
		grid  grid
		size  uint64
		data  []Run
		cut   uint64
		zeros []Run
		need  gridTestPlaced
	}{
		{"two nodes join one level lower", three, 192 * slot, []Run{{24, 30}, {32, 35}, {36, 40}, {42, 45}, {47, 48}, {71, 84}, {88, 89},
			{143, 144}, {162, 163}, {165, 166}, {171, 180}, {186, 190}}, 83, nil, gridTestPlaced{1, 48}},
		{"two nodes join one level lower, smaller", three, 36 * slot, []Run{{23, 36}}, 35, nil, gridTestPlaced{1, 0}},
		{"the cut divides a node beside the zeros", five, 160*slot - 100, []Run{{50, 51}, {81, 82}, {94, 95}, {159, 160}}, 157,
			[]Run{{81, 82}}, gridTestPlaced{0, 0}},
		{"the cut divides a node beside the zeros, smaller", five, 20 * slot, []Run{{5, 6}, {11, 12}, {13, 14}, {19, 20}}, 17,
			[]Run{{11, 12}}, gridTestPlaced{0, 0}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := missTestNewBench(t, gridTestDataCut(t, slot, tc.grid))
			h := b.run(t, tc.name, rand.New(rand.NewPCG(missTestSeed, 7)), 192, b.file(tc.size, tc.data...))
			size := tc.cut * slot
			h.step(t, missTestStep{what: "a cut", lowest: size, size: size})
			if len(tc.zeros) > 0 {
				h.step(t, missTestStep{what: "zeros", lowest: size, size: size, puts: missTestPuts(true, tc.zeros...)})
			}
			k := h.point(t)
			if joins := k.ways(b.q.ref).joins; !slices.Contains(joins, k.nodesAt(t, tc.need)[0]) {
				t.Errorf("the nodes that go by a join are %s, want the one of level %d at slot %d among them, or the case shows nothing (ADR 0064 "+
					"§13, The exact fetches)", h.text(joins), tc.need.level, tc.need.slot)
			}
		})
	}
}

// seal makes the steps so far the sealed set, and does its point, which fails: its root and
// its blocks are thrown away.
func (h *missTestRun) seal(t *testing.T) {
	t.Helper()
	k := h.point(t)
	h.sealed = k.ways(h.b.q.ref).joins
	h.since = make(map[uint64]bool)
	h.steps = append(h.steps, "  the seal, and the point of the sealed set fails")
}

// together says whether the point k joins a node that neither the sealed set nor the live
// one joins alone. A file that was cut is not judged.
func (h *missTestRun) together(t *testing.T, k *gridTestChecked) bool {
	t.Helper()
	joins := k.ways(h.b.q.ref).joins
	if len(joins) == 0 || k.e.Keep != k.old.size {
		return false
	}
	e := Edit{Keep: k.e.Keep, Size: k.e.Size}
	for _, ch := range k.e.Chunks {
		if h.since[ch.Index] {
			e.Chunks = append(e.Chunks, ch)
		}
	}
	live := &gridTestChecked{cut: k.cut, old: k.old, before: k.before, root: k.root, e: e, file: gridTestEdited(k.cut, k.old, e)}
	live.after = gridTestBuild(t, k.cut, h.b.q, live.file)
	alone := slices.Concat(h.sealed, live.ways(h.b.q.ref).joins)
	return slices.ContainsFunc(joins, func(r block.Ref) bool { return !slices.Contains(alone, r) })
}

// TestMissingTwoSets covers ADR 0068 §3, Why the blocks are enough, and §14, test 2: the
// point of a sealed set fails, and the next point has both sets. Each set has the blocks for
// which the last calls of its steps asked.
func TestMissingTwoSets(t *testing.T) {
	const slot = 4096
	random := 0
	for i, g := range slices.Concat(gridTestSmall, []grid{missTestFour}) {
		t.Run(fmt.Sprintf("%+v", g), func(t *testing.T) {
			b := missTestNewBench(t, gridTestDataCut(t, slot, g))
			missTestRandom(t, b, uint64(100000+10000*i), missTestSetHistories, 64, true, func(h *missTestRun, k *gridTestChecked) {
				if h.together(t, k) {
					random++
				}
			})
		})
	}
	t.Logf("seed %d: %d random points join a node only by both sets", missTestSeed, random)

	b := missTestNewBench(t, gridTestDataCut(t, slot, missTestFour))
	for _, tc := range []struct {
		name         string
		file         gridTestFile
		sealed, live Run

		// third says that a node joins that no set changes.
		third bool
	}{
		// Slots 0 to 7 have 6 entries after each half of the zeros, and 4 after both.
		{"zeros in two nodes that join", b.file(16*slot, Run{0, 16}), Run{1, 4}, Run{5, 8}, false},
		{"zeros in two nodes that join with a third", b.file(16*slot, Run{0, 9}), Run{1, 4}, Run{4, 8}, true},
		{"zeros in one node that joins its neighbour", b.file(8*slot, Run{0, 1}, Run{4, 8}), Run{5, 6}, Run{6, 8}, true},
	} {
		h := b.run(t, tc.name, rand.New(rand.NewPCG(missTestSeed, 4)), 64, tc.file)
		h.sets = true
		h.step(t, missTestStep{what: "zeros", lowest: h.size, size: h.size, puts: missTestPuts(true, tc.sealed)})
		h.seal(t)
		h.step(t, missTestStep{what: "zeros", lowest: h.size, size: h.size, puts: missTestPuts(true, tc.live)})
		if k := h.point(t); tc.third && !h.together(t, k) {
			t.Errorf("%s: no node is joined only by both sets, so the case shows nothing (ADR 0068 §14, test 2)", tc.name)
		}
	}
}

// TestMissingData covers ADR 0068 §3, the first and the fourth row: data and growth need
// exactly the nodes on the ways. Each call names one level, in the order of the file.
func TestMissingData(t *testing.T) {
	const slot, files = 4096, 150
	for i, g := range slices.Concat(gridTestSmall, []grid{missTestFour}) {
		b := missTestNewBench(t, gridTestDataCut(t, slot, g))
		r := rand.New(rand.NewPCG(missTestSeed, uint64(200000+i)))
		for n := range files {
			o := b.old(t, b.start(r, 64))
			p := Pending{Keep: o.file.size, Size: o.file.size}
			if n%2 == 0 {
				p.Size += r.Uint64N(20 * slot)
			}
			if r.IntN(2) == 0 {
				p.Zeros = missTestZeros()
			}
			slots := make(map[uint64]bool)
			for range r.IntN(5) {
				slots[r.Uint64N(b.slots(p.Size))] = true
			}
			p.Runs = missTestRuns(slices.Sorted(maps.Keys(slots)), r.IntN(2) == 0)

			var want [][]block.Ref
			level := -1
			for _, m := range o.ways(p) {
				if m.level != level {
					want = append(want, nil)
					level = m.level
				}
				if last := len(want) - 1; !slices.Contains(want[last], m.ref) {
					want[last] = append(want[last], m.ref)
				}
			}
			rounds, _, err := missTestLoop(b.looks, o.tree.root, p, make(map[block.Ref]*missTestHeld), o.fetch)
			if err != nil || !slices.EqualFunc(rounds, want, func(a, b []block.Ref) bool { return slices.Equal(a, b) }) {
				t.Fatalf("seed %d, grid %+v, file %d: the calls name %s, with the error %v, want %s, one level at each call (ADR 0068 §3)\n"+
					"the old file has %d bytes: %s\nthe size is %d and the runs are %v", missTestSeed, g, n, o.text(slices.Concat(rounds...)), err,
					o.text(slices.Concat(want...)), o.file.size, gridTestSketch(o.file), p.Size, p.Runs)
			}
		}
	}
}

// TestMissingFullNeighbour covers ADR 0068 §3, the fifth row: one zero chunk in a full node
// beside a full one names only the way. With 13 to 15 slots the last two nodes are not both
// full, so the slots from 8 on are left out there.
func TestMissingFullNeighbour(t *testing.T) {
	const slot = 4096
	b := missTestNewBench(t, gridTestDataCut(t, slot, missTestFour))
	for n := uint64(8); n <= 16; n++ {
		o := b.old(t, b.file(n*slot, Run{0, n}))
		for i := range n {
			if n > 12 && n < 16 && i >= 8 {
				continue
			}
			zero := Run{i, i + 1}
			o.names(t, fmt.Sprintf("%d full slots and zeros in slot %d", n, i),
				Pending{Keep: n * slot, Size: n * slot, Runs: []Run{zero}, Zeros: missTestZeros(zero)},
				gridTestPlaced{1, 0}, gridTestPlaced{0, i / 4 * 4})
		}
	}

	// With a top node of level 2, the bounds allow a neighbour of level 1 too.
	for i := range uint64(64) {
		h := b.run(t, "64 full slots", rand.New(rand.NewPCG(missTestSeed, 5)), 64, b.file(64*slot, Run{0, 64}))
		h.play(t, []missTestStep{{what: "zeros", lowest: h.size, size: h.size, puts: missTestPuts(true, Run{i, i + 1})}})
	}

	b = missTestNewBench(t, gridTestDataCut(t, slot, gridTestReal))
	o := b.old(t, b.file(3276*slot, Run{0, 3276}))
	for _, i := range []uint64{0, 5, 1637, 1638, 3275} {
		zero := Run{i, i + 1}
		o.names(t, fmt.Sprintf("two full nodes of the real grid and zeros in slot %d", i),
			Pending{Keep: 3276 * slot, Size: 3276 * slot, Runs: []Run{zero}, Zeros: missTestZeros(zero)},
			gridTestPlaced{1, 0}, gridTestPlaced{0, i / 1638 * 1638})
	}
}

// TestMissingZeros covers ADR 0068 §3, the fifth row, for zeros, by hand.
func TestMissingZeros(t *testing.T) {
	const slot = 4096
	b := missTestNewBench(t, gridTestDataCut(t, slot, missTestFour))
	for _, tc := range []struct {
		name  string
		size  uint64
		data  []Run
		zeros Run
		want  []gridTestPlaced
	}{
		// Slots 0 to 3 have 4 entries, and then 2. Slots 4 to 7 have 2.
		{"one zero chunk, and both nodes fit in one", 16 * slot, []Run{{1, 2}, {3, 5}, {8, 16}}, Run{1, 2},
			[]gridTestPlaced{{1, 0}, {0, 0}, {0, 4}}},

		// Slots 8 to 15 become a hole, a chunk and a hole, and then slots 0 to 15 have 4 entries.
		{"a join over two lengths", 16 * slot, []Run{{0, 1}, {8, 13}}, Run{8, 12},
			[]gridTestPlaced{{1, 0}, {0, 0}, {0, 8}, {0, 12}}},
		{"zeros in a hole beside two full nodes", 16 * slot, []Run{{0, 8}}, Run{8, 16}, []gridTestPlaced{{1, 0}}},
		{"zeros at the end of the file", 8 * slot, []Run{{0, 1}, {4, 8}}, Run{5, 8}, []gridTestPlaced{{1, 0}, {0, 0}, {0, 4}}},
		{"zeros at the end, and a short last chunk", 7*slot + 100, []Run{{0, 1}, {4, 8}}, Run{5, 8},
			[]gridTestPlaced{{1, 0}, {0, 0}, {0, 4}}},
	} {
		o := b.old(t, b.file(tc.size, tc.data...))
		o.names(t, tc.name, Pending{Keep: tc.size, Size: tc.size, Runs: []Run{tc.zeros}, Zeros: missTestZeros(tc.zeros)}, tc.want...)
	}

	// Zeros in any of the slots 4 to 7.
	for _, size := range []uint64{8 * slot, 7*slot + 100} {
		for pattern := range uint64(16) {
			puts := make(map[uint64]bool)
			for i := range uint64(4) {
				if pattern>>i&1 == 1 {
					puts[4+i] = true
				}
			}
			h := b.run(t, "zeros at the end of the file", rand.New(rand.NewPCG(missTestSeed, 6)), 64, b.file(size, Run{0, 1}, Run{4, 8}))
			h.play(t, []missTestStep{{what: "zeros", lowest: size, size: size, puts: puts}})
		}
	}
}

// TestMissingCuts covers ADR 0068 §3, the fifth row, for a cut, by hand. Growth after a cut
// is in missTestByHand.
func TestMissingCuts(t *testing.T) {
	const slot = 4096
	b := missTestNewBench(t, gridTestDataCut(t, slot, missTestFour))
	real := missTestNewBench(t, gridTestDataCut(t, slot, gridTestReal))

	sixteen := b.old(t, b.file(16*slot, Run{0, 1}, Run{4, 16}))
	eight := b.old(t, b.file(8*slot, Run{0, 1}, Run{4, 5}, Run{6, 8}))

	// The node of level 1 over slots 0 to 15 has one entry, whose node has 4.
	hidden := b.old(t, b.file(32*slot, Run{0, 1}, Run{8, 9}, Run{16, 32}))

	// Slots 0 to 1637 have 1000 entries: 500 chunks and 500 holes.
	var data []Run
	for i := uint64(0); i <= 998; i += 2 {
		data = append(data, Run{i, i + 1})
	}
	thousand := real.old(t, real.file(3276*slot, append(data, Run{1638, 3276})...))
	if n := len(thousand.tree.nodes[1].entries); len(thousand.tree.nodes) != 3 || n != 1000 {
		t.Fatalf("the file has %d nodes, and its first leaf node %d entries, want 3 and 1000 (ADR 0064 §2)", len(thousand.tree.nodes), n)
	}

	half := Run{6, 7}
	const middle = 6*slot + slot/2
	for _, tc := range []struct {
		name string
		old  *missTestOld
		p    Pending
		want []gridTestPlaced
	}{
		{"16 slots to 6", sixteen, Pending{Keep: 6 * slot, Size: 6 * slot}, []gridTestPlaced{{1, 0}, {0, 0}, {0, 4}}},
		{"16 slots to 1", sixteen, Pending{Keep: slot, Size: slot}, []gridTestPlaced{{1, 0}, {0, 0}}},
		{"inside slot 6, and what stays is zeros", eight,
			Pending{Keep: middle, Size: middle, Runs: []Run{half}, Zeros: missTestZeros(half)}, []gridTestPlaced{{1, 0}, {0, 0}, {0, 4}}},
		{"inside slot 6, and what stays is data", eight,
			Pending{Keep: middle, Size: middle, Runs: []Run{half}, Zeros: missTestZeros()}, []gridTestPlaced{{1, 0}, {0, 4}}},
		{"1000 and 638 entries", thousand, Pending{Keep: 2276 * slot, Size: 2276 * slot}, []gridTestPlaced{{1, 0}, {0, 0}, {0, 1638}}},
		{"1000 and 639 entries", thousand, Pending{Keep: 2277 * slot, Size: 2277 * slot}, []gridTestPlaced{{1, 0}, {0, 1638}}},
		{"a node with one entry, to 17 slots", hidden, Pending{Keep: 17 * slot, Size: 17 * slot},
			[]gridTestPlaced{{2, 0}, {1, 0}, {1, 16}, {0, 16}}},
		{"a node with one entry, to 20 slots", hidden, Pending{Keep: 20 * slot, Size: 20 * slot},
			[]gridTestPlaced{{2, 0}, {1, 0}, {1, 16}, {0, 16}}},
	} {
		tc.old.names(t, "a cut, "+tc.name, tc.p, tc.want...)
	}
}

// TestMissingLeaves covers ADR 0068 §3 for the inode file: the old leaf of each changed
// slot is named after the nodes, also if the root is a leaf. A hole has none.
func TestMissingLeaves(t *testing.T) {
	const slot = 65536
	b := missTestNewBench(t, gridTestInodeCut(missTestFour))
	leaf := func(o *missTestOld, i uint64) block.Ref { return gridTestRef(seal.KindInodeFile, o.file.slot(i)) }
	tree := b.old(t, b.file(8*slot, Run{0, 3}, Run{5, 8}))
	top, low, high := tree.at(t, gridTestPlaced{1, 0}), tree.at(t, gridTestPlaced{0, 0}), tree.at(t, gridTestPlaced{0, 4})
	one := b.old(t, b.file(slot, Run{0, 1}))
	short := b.old(t, b.file(100, Run{0, 1}))
	hole := b.old(t, b.file(slot))
	for _, tc := range []struct {
		name string
		old  *missTestOld
		p    Pending
		want [][]block.Ref
	}{
		{"slots 0 and 3 to 5, with holes in 3 and 4", tree, Pending{Keep: 8 * slot, Size: 8 * slot, Runs: []Run{{0, 1}, {3, 6}}, Leaves: true},
			[][]block.Ref{top, slices.Concat(low, high), {leaf(tree, 0), leaf(tree, 5)}}},
		{"the same without Leaves", tree, Pending{Keep: 8 * slot, Size: 8 * slot, Runs: []Run{{0, 1}, {3, 6}}},
			[][]block.Ref{top, slices.Concat(low, high)}},
		{"growth without a changed slot", tree, Pending{Keep: 8 * slot, Size: 9 * slot, Leaves: true}, [][]block.Ref{top, high}},
		{"a root that is a leaf", one, Pending{Keep: slot, Size: slot, Runs: []Run{{0, 1}}, Leaves: true}, [][]block.Ref{{leaf(one, 0)}}},
		{"a root that is a leaf, without Leaves", one, Pending{Keep: slot, Size: slot, Runs: []Run{{0, 1}}}, nil},
		{"a root that is a short leaf, and growth", short, Pending{Keep: 100, Size: 2 * slot, Runs: []Run{{0, 2}}, Leaves: true},
			[][]block.Ref{{leaf(short, 0)}}},
		{"a root that is a hole", hole, Pending{Keep: slot, Size: slot, Runs: []Run{{0, 1}}, Leaves: true}, nil},
	} {
		rounds, _, err := missTestLoop(b.looks, tc.old.tree.root, tc.p, make(map[block.Ref]*missTestHeld), tc.old.fetch)
		if err != nil || !slices.EqualFunc(rounds, tc.want, func(a, b []block.Ref) bool { return slices.Equal(a, b) }) {
			t.Errorf("%s: the calls name %s, with the error %v, want %s, one level at each call (ADR 0068 §3)", tc.name,
				tc.old.text(slices.Concat(rounds...)), err, tc.old.text(slices.Concat(tc.want...)))
		}
	}

	// A held leaf that is one byte short. In the tree the node over slots 4 to 7 is missing.
	cut := func(o *missTestOld, i uint64) []byte { return o.file.slot(i)[:len(o.file.slot(i))-1] }
	held := map[block.Ref][]byte{top[0]: tree.stored[top[0]], low[0]: tree.stored[low[0]], leaf(tree, 0): cut(tree, 0)}
	missTestMalformed(t, "a held leaf that is short", b.looks, tree.tree.root,
		Pending{Keep: 8 * slot, Size: 8 * slot, Runs: []Run{{0, 1}, {5, 6}}, Leaves: true}, held, leaf(tree, 0), RuleLeaf)
	missTestMalformed(t, "a held leaf that is short, and is the root", b.looks, one.tree.root,
		Pending{Keep: slot, Size: slot, Runs: []Run{{0, 1}}, Leaves: true}, map[block.Ref][]byte{leaf(one, 0): cut(one, 0)}, leaf(one, 0), RuleLeaf)
}

// missTestFails calls Missing with these held blocks, once with judged false for each and
// once with judged true. It checks that the result is nil, and gives the error to judge.
func missTestFails(t *testing.T, what string, trees *Trees, old Root, p Pending, held map[block.Ref][]byte,
	judge func(what string, err error)) {
	t.Helper()
	for _, judged := range []bool{false, true} {
		form := fmt.Sprintf("%s, judged is %v", what, judged)
		need, err := trees.Missing(old, p, func(r block.Ref) ([]byte, bool) {
			b, ok := held[r]
			return b, ok && judged
		})
		if need != nil {
			t.Errorf("%s: Missing names %v with the error %v, want nil (ADR 0068 §3)", form, need, err)
		}
		judge(form, err)
	}
}

// missTestMalformed is missTestFails for a *MalformedError.
func missTestMalformed(t *testing.T, what string, trees *Trees, old Root, p Pending, held map[block.Ref][]byte, ref block.Ref, rule Rule) {
	t.Helper()
	missTestFails(t, what, trees, old, p, held, func(what string, err error) {
		t.Helper()
		gridTestWantMalformed(t, what, err, ref, rule)
	})
}

// missTestStops is missTestFails for one of the errors of the package.
func missTestStops(t *testing.T, what string, trees *Trees, old Root, p Pending, held map[block.Ref][]byte, want error) {
	t.Helper()
	missTestFails(t, what, trees, old, p, held, func(what string, err error) {
		t.Helper()
		if !errors.Is(err, want) {
			t.Errorf("%s: Missing = %v, want %v (ADR 0064 §8, §12, ADR 0068 §3)", what, err, want)
		}
	})
}

// TestMissingInvalid covers the contract of Pending, and ErrTooLarge.
func TestMissingInvalid(t *testing.T) {
	const slot = 4096
	b := missTestNewBench(t, gridTestDataCut(t, slot, missTestFour))
	o := b.old(t, b.file(32*slot, Run{0, 32}))
	root, largest := o.tree.root, b.c.layout.MaxSize()
	for _, tc := range []struct {
		name string
		p    Pending
		want error
	}{
		{"Keep above Size", Pending{Keep: 32 * slot, Size: 31 * slot}, ErrInvalid},
		{"Keep above the old size", Pending{Keep: 32*slot + 1, Size: 33 * slot}, ErrInvalid},
		{"an empty run", Pending{Keep: 32 * slot, Size: 32 * slot, Runs: []Run{{3, 3}}}, ErrInvalid},
		{"a run that ends before it begins", Pending{Keep: 32 * slot, Size: 32 * slot, Runs: []Run{{4, 3}}}, ErrInvalid},
		{"runs that overlap", Pending{Keep: 32 * slot, Size: 32 * slot, Runs: []Run{{0, 2}, {1, 3}}}, ErrInvalid},
		{"a run twice", Pending{Keep: 32 * slot, Size: 32 * slot, Runs: []Run{{0, 1}, {0, 1}}}, ErrInvalid},
		{"runs that are not in order", Pending{Keep: 32 * slot, Size: 32 * slot, Runs: []Run{{4, 5}, {0, 1}}}, ErrInvalid},
		{"a run that ends behind the last slot", Pending{Keep: 32 * slot, Size: 32 * slot, Runs: []Run{{31, 33}}}, ErrInvalid},
		{"a run behind the last slot", Pending{Keep: 32 * slot, Size: 32 * slot, Runs: []Run{{32, 33}}}, ErrInvalid},
		{"a run behind a short last slot", Pending{Keep: 32 * slot, Size: 32*slot + 1, Runs: []Run{{33, 34}}}, ErrInvalid},
		{"a run behind the new end", Pending{Keep: 5 * slot, Size: 5 * slot, Runs: []Run{{5, 6}}}, ErrInvalid},
		{"a run at slot 2^52", Pending{Keep: 32 * slot, Size: 32 * slot, Runs: []Run{{1 << 52, 1<<52 + 1}}}, ErrInvalid},
		{"a run to slot 2^64 - 1", Pending{Keep: 32 * slot, Size: 32 * slot, Runs: []Run{{0, 1<<64 - 1}}}, ErrInvalid},
		{"a run in an empty file, Keep 0", Pending{Runs: []Run{{0, 1}}}, ErrInvalid},
		{"a run behind the last slot, Keep 0", Pending{Size: 8 * slot, Runs: []Run{{8, 9}}}, ErrInvalid},
		{"an empty run, Keep 0", Pending{Size: 8 * slot, Runs: []Run{{1, 1}}}, ErrInvalid},
		{"Size above MaxSize", Pending{Keep: 32 * slot, Size: largest + 1}, ErrTooLarge},
		{"Size 2^64 - 1", Pending{Keep: 32 * slot, Size: 1<<64 - 1}, ErrTooLarge},
		{"Size above MaxSize, Keep 0", Pending{Size: largest + 1}, ErrTooLarge},
	} {
		missTestStops(t, tc.name, b.looks, root, tc.p, nil, tc.want)
	}
	need, err := b.looks.Missing(root, Pending{Keep: 32 * slot, Size: 32 * slot, Runs: []Run{{0, 1}}}, nil)
	if need != nil || !errors.Is(err, ErrInvalid) {
		t.Errorf("without a held, Missing = %v, %v, want nil and ErrInvalid (ADR 0068 §3)", need, err)
	}

	for _, tc := range []struct {
		name string
		p    Pending
	}{
		{"no runs", Pending{Keep: 32 * slot, Size: 32 * slot}},
		{"runs that touch", Pending{Keep: 32 * slot, Size: 32 * slot, Runs: []Run{{0, 1}, {1, 2}}}},
		{"a run in a short last slot", Pending{Keep: 32 * slot, Size: 32*slot + 1, Runs: []Run{{32, 33}}}},
		{"Size is MaxSize", Pending{Keep: 32 * slot, Size: largest, Runs: []Run{{largest/slot - 1, largest / slot}}}},
	} {
		if _, err := b.looks.Missing(root, tc.p, func(block.Ref) ([]byte, bool) { return nil, false }); err != nil {
			t.Errorf("%s: Missing = %v, want nil (ADR 0068 §3)", tc.name, err)
		}
	}
}

// TestMissingOrderOfTheErrors covers ADR 0064 §12, as TestSpliceOrderOfTheErrors does for
// Splice. With Keep above 0, each case has the faults of those after it too. With Keep 0 the
// old root is malformed and too deep, and that is not looked at. The first of these two cases
// has the fault of the second one too.
func TestMissingOrderOfTheErrors(t *testing.T) {
	const slot = 4096
	b := missTestNewBench(t, gridTestDataCut(t, slot, missTestFour))
	largest := b.c.layout.MaxSize()

	// A tree has a used of at least 1, and 3 slots are too few for a depth of 2.
	malformed := Root{Size: 3 * slot, Depth: 2, Name: seal.Name{1}}
	deep := Root{Size: 3 * slot, Used: 3 * slot, Depth: 2, Name: seal.Name{1}}
	wrong := []Run{{5, 5}}
	missTestMalformed(t, "a malformed old root first", b.looks, malformed, Pending{Keep: 2 * slot, Size: largest + 1, Runs: wrong}, nil,
		block.Ref{}, RuleRootUsed)
	missTestStops(t, "then Size", b.looks, deep, Pending{Keep: 2 * slot, Size: largest + 1, Runs: wrong}, nil, ErrTooLarge)
	missTestStops(t, "then the other fields", b.looks, deep, Pending{Keep: 2 * slot, Size: 2 * slot, Runs: wrong}, nil, ErrInvalid)
	missTestStops(t, "then the depth", b.looks, deep, Pending{Keep: 2 * slot, Size: 2 * slot, Runs: []Run{{0, 1}}}, nil, ErrLayout)
	missTestStops(t, "Keep 0, Size first", b.looks, malformed, Pending{Size: largest + 1, Runs: wrong}, nil, ErrTooLarge)
	missTestStops(t, "Keep 0, then the other fields", b.looks, malformed, Pending{Size: 2 * slot, Runs: wrong}, nil, ErrInvalid)
}

// TestMissingJudgesHeldNodes covers ADR 0068 §3, The step judges the blocks that it holds,
// and ADR 0064 §8: each held node is judged at each call, whatever judged says, and also if
// other blocks are missing. The first fault from the top down is the one that counts.
func TestMissingJudgesHeldNodes(t *testing.T) {
	const slot = 4096
	c := gridTestDataCut(t, slot, missTestFour)
	b := missTestNewBench(t, c)
	old := b.file(32*slot, Run{0, 32})
	write := Edit{32 * slot, 32 * slot, gridTestNew(c, 32*slot, 0)}

	// The top, the nodes of level 1 over slots 0 and 16, and that of level 0 over slot 0.
	const top, left, right, low = 0, 1, 2, 3
	p := Pending{Keep: 32 * slot, Size: 32 * slot, Runs: []Run{{0, 1}, {20, 21}}}
	k := gridTestEdit(t, c, old, write)
	if len(k.before.nodes) != 11 || k.before.nodes[right].off != 16*slot || k.before.nodes[low].level != 0 {
		t.Fatalf("32 full slots have %d nodes, want 1, 2 and 8 (ADR 0064 §2)", len(k.before.nodes))
	}
	ref := func(place int) block.Ref { return k.before.nodes[place].ref }
	held := func(bad []int, good ...int) map[block.Ref][]byte {
		blocks := make(map[block.Ref][]byte)
		for _, place := range good {
			blocks[ref(place)] = k.before.nodes[place].plaintext
		}
		for _, place := range bad {
			blocks[ref(place)] = gridTestMagic(slices.Clone(k.before.nodes[place].plaintext))
		}
		return blocks
	}
	missTestMalformed(t, "the top node is malformed", b.looks, k.root, p, held([]int{top}), ref(top), RuleMagic)
	missTestMalformed(t, "a node of level 1 is malformed, and the other is missing", b.looks, k.root, p, held([]int{left}, top), ref(left),
		RuleMagic)
	missTestMalformed(t, "a node of level 0 is malformed, and one of level 1 is missing", b.looks, k.root, p, held([]int{low}, top, left),
		ref(low), RuleMagic)
	missTestMalformed(t, "the top node and one below it are malformed", b.looks, k.root, p, held([]int{top, left}), ref(top), RuleMagic)
	missTestMalformed(t, "a node of level 0 and a later one of level 1 are malformed", b.looks, k.root, p, held([]int{low, right}, top, left),
		ref(right), RuleMagic)

	less := k.root
	less.Used -= slot
	missTestMalformed(t, "a false used of the root", b.looks, less, p, held(nil, top), block.Ref{}, RuleRootUsed)

	// A false entry in the node above. That node and those over it are made again.
	for _, place := range []int{left, low} {
		for name, edit := range map[string]func(e *Entry){
			"used":  func(e *Entry) { e.Child.Used -= slot },
			"count": func(e *Entry) { e.Child.Entries = 3 },
			"end":   func(e *Entry) { e.Child.HoleFirst = true },
		} {
			k := gridTestEdit(t, c, old, write)
			root, swaps := k.falsify(t, place, edit)
			bad := k.before.nodes[place]
			blocks := map[block.Ref][]byte{bad.ref: bad.plaintext}
			for _, made := range swaps {
				blocks[made] = k.blocks.blocks[made]
			}
			missTestMalformed(t, fmt.Sprintf("a false %s of the node of level %d", name, bad.level), b.looks, root, p, blocks, bad.ref, RuleChild)
		}
	}

	// Sound nodes that are not on the grid.
	h := &gridTestHand{t: t, c: c, b: gridTestNewBlocks(t)}
	fits := h.node(1, h.slots(1, -3), h.slots(1, -3), h.slots(4))
	missTestStops(t, "a top node with two siblings that fit in one node", b.looks, gridTestRoot(1, fits),
		Pending{Keep: 12 * slot, Size: 12 * slot, Runs: []Run{{0, 1}}}, h.b.blocks, ErrLayout)

	threes := gridTestDataCut(t, slot, gridTestSmall[0])
	h = &gridTestHand{t: t, c: threes, b: gridTestNewBlocks(t)}
	middle := func() Entry { return h.node(1, h.slots(1, -2), h.slots(-2, 1), h.slots(-5, 1)) }
	first, last := middle(), middle()
	above := h.node(2, first, last)
	blocks := map[block.Ref][]byte{
		gridTestNodeRef(above): h.b.blocks[gridTestNodeRef(above)],
		gridTestNodeRef(first): h.b.blocks[gridTestNodeRef(first)],
	}
	missTestStops(t, "a node of level 1 that is off the grid, and the other is missing", missTestNewBench(t, threes).looks,
		gridTestRoot(2, above), Pending{Keep: 24 * slot, Size: 24 * slot, Runs: []Run{{0, 1}, {12, 13}}}, blocks, ErrLayout)
}

// TestMissingFalseClaims covers ADR 0068 §3 and ADR 0064 §8: an entry of a held node that
// claims more entries for its child than its slots can have.
func TestMissingFalseClaims(t *testing.T) {
	const slot = 4096
	claim := func(name byte, slots uint64, entries int) Entry {
		return Entry{Name: seal.Name{name}, Span: slots * slot, Child: Shape{Used: slots * slot, Entries: entries}}
	}
	four := gridTestDataCut(t, slot, missTestFour)
	real := gridTestDataCut(t, slot, gridTestReal)
	var many []Entry
	for range 1306 {
		many = append(many, claim(1, 1638, 1310))
	}
	many = append(many, Entry{Span: (2048 - 1306) * 1638 * slot})
	for _, tc := range []struct {
		name    string
		cut     gridTestCut
		level   int
		entries []Entry
		runs    []Run
	}{
		{"two nodes of level 1 over 4 slots", four, 2, []Entry{claim(1, 4, 4), claim(2, 4, 4), {Span: 32 * slot}},
			[]Run{{8, 9}, {16, 17}, {32, 33}}},
		{"a node of level 0 over the last slot", four, 1, []Entry{claim(1, 4, 4), claim(2, 1, 2)}, []Run{{0, 1}}},
		{"1306 nodes of the real grid", real, 2, many, []Run{{1306 * 1638, 1306*1638 + 1}}},
	} {
		b := gridTestNewBlocks(t)
		top := gridTestNode(t, tc.cut.grid, b, tc.level, tc.entries...)
		root := gridTestRoot(tc.level, top)
		ref := gridTestNodeRef(top)
		if _, err := tc.cut.layout.DecodeNode(b.blocks[ref], Expect{Level: tc.level, Span: root.Size, Last: true, Top: true}); err != nil {
			t.Fatalf("%s: DecodeNode of the top node = %v, want nil, so that only the claim is wrong (ADR 0064 §8)", tc.name, err)
		}
		looks := missTestNewBench(t, tc.cut).looks
		p := Pending{Keep: root.Size, Size: root.Size, Runs: tc.runs}
		need, err := looks.Missing(root, p, func(block.Ref) ([]byte, bool) { return nil, false })
		if err != nil || !slices.Equal(need, []block.Ref{ref}) {
			t.Errorf("%s: before the top node is held, Missing = %v, %v, want that node and nil (ADR 0068 §3)", tc.name, need, err)
		}
		missTestStops(t, tc.name, looks, root, p, b.blocks, ErrLayout)
		if tc.level == 2 && tc.cut.grid == missTestFour {
			// This is what the point would meet.
			_, _, err := gridTestTrees(t, tc.cut, b).Splice(context.Background(), root,
				Edit{Keep: root.Size, Size: root.Size, Chunks: gridTestNew(tc.cut, root.Size, 8, 16, 32)})
			if !errors.Is(err, ErrLayout) {
				t.Errorf("%s: Splice = %v, want ErrLayout (ADR 0064 §8, A new tree can need one level more)", tc.name, err)
			}
		}
	}

	// True nodes that claim exactly as much as they may.
	b := missTestNewBench(t, four)
	for n := uint64(2); n <= 64; n++ {
		for _, size := range []uint64{n * slot, (n-1)*slot + 100} {
			o := b.old(t, b.file(size, Run{0, n}))
			_, _, err := missTestLoop(b.looks, o.tree.root, Pending{Keep: size, Size: size, Runs: []Run{{0, n}}},
				make(map[block.Ref]*missTestHeld), o.fetch)
			if err != nil {
				t.Errorf("a file of %d bytes that is all data: %v, want nil (ADR 0068 §3)", size, err)
			}
		}
	}
	b = missTestNewBench(t, real)
	for _, size := range []uint64{3277 * slot, 3276*slot + 100} {
		o := b.old(t, b.file(size, Run{0, 3277}))
		o.names(t, "a file of the real grid that is all data", Pending{Keep: size, Size: size, Runs: []Run{{0, 1}, {3276, 3277}}},
			gridTestPlaced{1, 0}, gridTestPlaced{0, 0}, gridTestPlaced{0, 3276})
	}
}

// TestMissingKeep0 covers ADR 0068 §3, the row A truncate to 0: nothing of the old root is
// looked at, nothing is named, and held is never asked.
func TestMissingKeep0(t *testing.T) {
	const slot = 4096
	b := missTestNewBench(t, gridTestDataCut(t, slot, missTestFour))
	lost := b.old(t, b.file(32*slot, Run{0, 32}))
	for name, old := range map[string]Root{
		"an old tree that is lost":  lost.tree.root,
		"a malformed old root":      {Size: 2 * slot, Used: 2 * slot, Name: seal.Name{1}},
		"a depth that is too deep":  {Size: 3 * slot, Used: 3 * slot, Depth: 2, Name: seal.Name{1}},
		"an old root above MaxSize": {Size: 1<<64 - 1, Depth: 200},
	} {
		for what, p := range map[string]Pending{
			"Size 0":   {},
			"a hole":   {Size: 5 * slot},
			"data":     {Size: 5*slot + 10, Runs: []Run{{0, 6}}},
			"zeros":    {Size: 32 * slot, Runs: []Run{{0, 32}}, Zeros: missTestZeros(Run{0, 32})},
			"inline":   {Size: 100, Runs: []Run{{0, 1}}},
			"a growth": {Size: 60 * slot, Runs: []Run{{2, 3}, {50, 51}}},
		} {
			need, err := b.looks.Missing(old, p, func(r block.Ref) ([]byte, bool) {
				t.Errorf("%s, Keep 0, %s: Missing asks held for %v, want never (ADR 0068 §3)", name, what, r)
				return nil, false
			})
			if len(need) != 0 || err != nil {
				t.Errorf("%s, Keep 0, %s: Missing = %v, %v, want no block and nil (ADR 0068 §3)", name, what, need, err)
			}
		}
	}
}

// TestMissingEachRefOnce covers the result of Missing: a block that is at several places is
// named once.
func TestMissingEachRefOnce(t *testing.T) {
	const slot = 4096
	c := gridTestDataCut(t, slot, missTestFour)
	b := missTestNewBench(t, c)
	o := b.old(t, gridTestSame(c, 64, func(uint64) bool { return true }))
	want := slices.Concat(o.at(t, gridTestPlaced{2, 0}), o.at(t, gridTestPlaced{1, 0}), o.at(t, gridTestPlaced{0, 0}))
	if len(o.tree.nodes) != 21 || len(o.tree.blocks) != 4 {
		t.Fatalf("64 equal chunks have %d nodes and %d blocks, want 21 and 4 (ADR 0064 §2)", len(o.tree.nodes), len(o.tree.blocks))
	}
	rounds, _, err := missTestLoop(b.looks, o.tree.root, Pending{Keep: 64 * slot, Size: 64 * slot, Runs: []Run{{0, 64}}},
		make(map[block.Ref]*missTestHeld), o.fetch)
	if got := slices.Concat(rounds...); err != nil || !slices.Equal(got, want) {
		t.Errorf("64 equal chunks: Missing names %v, with the error %v, want each of %v once (ADR 0068 §3)", got, err, want)
	}
}

// TestMissingIsPure covers ADR 0068 §3 and §8: calls at the same time share all arguments
// and give the same result, and change no held block. The Blocks of these Trees fails the
// test at each call of Name and Fetch.
func TestMissingIsPure(t *testing.T) {
	const slot, calls = 4096, 16
	b := missTestNewBench(t, gridTestDataCut(t, slot, missTestFour))
	o := b.old(t, b.file(32*slot, Run{0, 1}, Run{8, 9}, Run{16, 32}))
	nodes := o.at(t, gridTestPlaced{2, 0}, gridTestPlaced{1, 0}, gridTestPlaced{1, 16}, gridTestPlaced{0, 16})
	p := Pending{Keep: 17 * slot, Size: 20 * slot, Runs: []Run{{3, 4}, {16, 17}}, Zeros: missTestZeros(Run{16, 17})}
	for n := range len(nodes) + 1 {
		held := make(map[block.Ref][]byte)
		for _, r := range nodes[:n] {
			held[r] = slices.Clone(o.stored[r])
		}
		var needs [calls][]block.Ref
		var errs [calls]error
		var wg sync.WaitGroup
		start := make(chan struct{})
		for i := range calls {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				needs[i], errs[i] = b.looks.Missing(o.tree.root, p, func(r block.Ref) ([]byte, bool) { return held[r], i%2 == 0 })
			}()
		}
		close(start)
		wg.Wait()
		for i := range calls {
			if errs[i] != nil || !slices.Equal(needs[i], needs[0]) {
				t.Errorf("with %d held nodes, call %d of %d at once = %s and %v, want %s and nil (ADR 0068 §3)", n, i, calls, o.text(needs[i]),
					errs[i], o.text(needs[0]))
			}
		}
		for r, p := range held {
			if !bytes.Equal(p, o.stored[r]) {
				t.Errorf("with %d held nodes, Missing changed %s (ADR 0068 §3)", n, o.text([]block.Ref{r}))
			}
		}
	}
}
