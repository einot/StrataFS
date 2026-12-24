package inode

// Test 22 of ADR 0065 §15, and "The same rule in detail" of §7. These need small
// limits, which only the seam newPlacer of §12 takes, so this file is inside the
// package. The names of its helpers begin with slow or newSlow, to stay clear of the
// names of the code. Only methods of the slow types have other names.

import (
	"errors"
	"fmt"
	"math"
	"math/bits"
	"math/rand/v2"
	"slices"
	"testing"
)

// slowNone is no block.
const slowNone uint64 = math.MaxUint64

// slowEnd is the first block above every number.
const slowEnd uint64 = 1 << 31

func slowAt(block uint64, record int) Number {
	return Number(block*PerBlock) + Number(record)
}

// slowNew calls newPlacer. The ADR gives its arguments and not its results, so this
// takes the Placer alone, or the Placer and an error.
func slowNew(t *testing.T, end uint64, l limits) *Placer {
	t.Helper()
	first := func(results ...any) *Placer {
		for _, r := range results[1:] {
			if r != nil {
				t.Fatalf("newPlacer of %d blocks gives %v, want no error (ADR 0065 §12)", end, r)
			}
		}
		return results[0].(*Placer)
	}
	return first(newPlacer(slowAt(end, 0), l))
}

// slowBlock is a known block of the model. used is the time of its last use.
type slowBlock struct {
	free Mask
	used int
}

func (b *slowBlock) count() int {
	n := 0
	for _, word := range b.free {
		n += bits.OnesCount64(word)
	}
	return n
}

// slowDir is a directory that the model follows. The newest block of list is last.
type slowDir struct {
	count   int
	current uint64
	list    []uint64
	used    int
}

// slowPlacer is §7 of ADR 0065 as a plain program. It looks at everything for each
// choice. It is written from the text alone.
type slowPlacer struct {
	l      limits
	end    uint64 // in blocks
	stuck  bool   // after NoGrowth
	shared uint64
	blocks map[uint64]*slowBlock
	dirs   map[Number]*slowDir
	clock  int

	steps                [9]int
	lostBlocks, lostDirs int
	kept                 int // old blocks of a role that only the role saved
	swapped              int // directories whose place a Give took for another
	doubled              int // Gives and Undos of a number that was free
}

func newSlowPlacer(end uint64, l limits) *slowPlacer {
	return &slowPlacer{l: l, end: end, shared: slowNone, blocks: make(map[uint64]*slowBlock), dirs: make(map[Number]*slowDir)}
}

// isCurrent says if b is the current block of a directory other than except.
func (m *slowPlacer) isCurrent(b uint64, except Number) bool {
	for n, d := range m.dirs {
		if n != except && d.current == b {
			return true
		}
	}
	return false
}

// mostFree is the block with the most free records, if it has at least least. Of
// two equal ones it is the lower. If ordinary is set, no block with a role counts.
func (m *slowPlacer) mostFree(least int, ordinary bool) uint64 {
	best, most := slowNone, 0
	for b, block := range m.blocks {
		n := block.count()
		if n < least || n < most || n == most && b > best {
			continue
		}
		if ordinary && (b == m.shared || m.isCurrent(b, 0)) {
			continue
		}
		best, most = b, n
	}
	return best
}

// slowChoice is what a Take will do. Step 7 is the choice when no block can begin,
// and step 8 is an error.
type slowChoice struct {
	step   int
	block  uint64
	begins bool
	err    error
}

// choose is the six steps, and changes nothing.
func (m *slowPlacer) choose(dir Number) slowChoice {
	own := uint64(dir) / PerBlock
	if b := m.blocks[own]; b != nil && b.count() > 0 {
		return slowChoice{step: 1, block: own}
	}
	d := m.dirs[dir]
	if d != nil {
		if b := m.blocks[d.current]; b != nil && b.count() > 0 {
			return slowChoice{step: 2, block: d.current}
		}
		for _, b := range slices.Backward(d.list) {
			if m.blocks[b].count() >= m.l.freed && !m.isCurrent(b, dir) {
				return slowChoice{step: 3, block: b}
			}
		}
	}
	step, begin := 5, 6
	if d == nil || d.count < m.l.first {
		if b := m.blocks[m.shared]; b != nil && b.count() > 0 {
			return slowChoice{step: 4, block: m.shared}
		}
		step, begin = 4, 4
	}
	if b := m.mostFree(m.l.common, true); b != slowNone {
		return slowChoice{step: step, block: b}
	}
	if !m.stuck && m.end < slowEnd {
		return slowChoice{step: begin, block: m.end, begins: true}
	}
	if b := m.mostFree(1, false); b != slowNone {
		return slowChoice{step: 7, block: b}
	}
	if m.stuck {
		return slowChoice{step: 8, err: ErrNoGrowth}
	}
	return slowChoice{step: 8, err: ErrFull}
}

// oldestDir is the directory that was used longest ago.
func (m *slowPlacer) oldestDir() Number {
	var oldest Number
	for n, d := range m.dirs {
		if oldest == 0 || d.used < m.dirs[oldest].used {
			oldest = n
		}
	}
	return oldest
}

// oldestBlock is the block that was used longest ago, of those without a role.
func (m *slowPlacer) oldestBlock() uint64 {
	oldest := slowNone
	for b, block := range m.blocks {
		if b == m.shared || m.isCurrent(b, 0) {
			continue
		}
		if oldest == slowNone || block.used < m.blocks[oldest].used {
			oldest = b
		}
	}
	return oldest
}

func (m *slowPlacer) follow(dir Number) *slowDir {
	d := m.dirs[dir]
	if d == nil {
		if len(m.dirs) >= m.l.dirs {
			delete(m.dirs, m.oldestDir())
			m.lostDirs++
		}
		d = &slowDir{current: slowNone}
		m.dirs[dir] = d
	}
	return d
}

func (m *slowPlacer) add(block uint64, free Mask) {
	if len(m.blocks) >= m.l.blocks {
		m.forget(m.oldestBlock())
		m.lostBlocks++
	}
	m.blocks[block] = &slowBlock{free: free, used: m.clock}
}

// apply makes the change of a choice without an error. Roles change after room was
// made, so the old block of a role is not forgotten.
func (m *slowPlacer) apply(dir Number, c slowChoice) Number {
	m.clock++
	m.steps[c.step]++
	outside := c.block != uint64(dir)/PerBlock
	d := m.dirs[dir]
	if outside {
		d = m.follow(dir)
		d.count++
	}
	if d != nil {
		d.used = m.clock
	}
	if c.begins {
		old := m.blocks[m.shared]
		if c.step == 6 {
			old = m.blocks[d.current]
		}
		if old != nil && len(m.blocks) >= m.l.blocks && old.used < m.blocks[m.oldestBlock()].used {
			m.kept++
		}
		m.add(c.block, Mask{math.MaxUint64, math.MaxUint64, math.MaxUint64, math.MaxUint64})
		m.end++
	}
	switch c.step {
	case 3, 5, 6:
		d.current = c.block
		if m.shared == c.block {
			m.shared = slowNone
		}
	case 4:
		m.shared = c.block
	}
	b := m.blocks[c.block]
	b.used = m.clock
	for i := range PerBlock {
		if b.free[i/64]>>(i%64)&1 == 1 {
			b.free[i/64] &^= 1 << (i % 64)
			return slowAt(c.block, i)
		}
	}
	return 0
}

func (m *slowPlacer) learn(block uint64, free Mask) {
	if m.blocks[block] != nil || block >= m.end {
		return
	}
	if block == 0 {
		free[0] &^= 3
	}
	m.clock++
	m.add(block, free)
}

// release makes n free if its block is known, and says if it is. If n is free
// already, it stays free, and the block is used all the same.
func (m *slowPlacer) release(n Number) bool {
	b := m.blocks[uint64(n)/PerBlock]
	if b == nil {
		return false
	}
	if b.free[n%PerBlock/64]>>(n%64)&1 == 1 {
		m.doubled++
	}
	m.clock++
	b.free[n%PerBlock/64] |= 1 << (n % 64)
	b.used = m.clock
	return true
}

func (m *slowPlacer) undo(n, dir Number) {
	m.release(n)
	if d := m.dirs[dir]; d != nil && n/PerBlock != dir/PerBlock {
		d.count = max(d.count-1, 0)
	}
}

// give forgets n as a directory before it makes room for dir.
func (m *slowPlacer) give(n, dir Number) {
	swap := m.dirs[n] != nil && m.dirs[dir] == nil && len(m.dirs) >= m.l.dirs
	delete(m.dirs, n)
	if !m.release(n) {
		return
	}
	if swap {
		m.swapped++
	}
	d := m.follow(dir)
	d.used = m.clock
	block := uint64(n) / PerBlock
	d.list = append(slices.DeleteFunc(d.list, func(b uint64) bool { return b == block }), block)
	if len(d.list) > m.l.perDir {
		d.list = d.list[1:]
	}
}

func (m *slowPlacer) forget(block uint64) {
	if m.blocks[block] == nil {
		return
	}
	delete(m.blocks, block)
	if m.shared == block {
		m.shared = slowNone
	}
	for _, d := range m.dirs {
		if d.current == block {
			d.current = slowNone
		}
		d.list = slices.DeleteFunc(d.list, func(b uint64) bool { return b == block })
	}
}

func (m *slowPlacer) noGrowth(end uint64) {
	m.end, m.stuck = end, true
	for b := range m.blocks {
		if b >= end {
			m.forget(b)
		}
	}
}

// slowObject is an object and the directory that it is in.
type slowObject struct{ n, dir Number }

// slowWorld is a caller that keeps the promises of §16. It runs each call on the
// Placer and on the model. taken and seen are the lists of test 22 of §15.
type slowWorld struct {
	t   *testing.T
	rng *rand.Rand
	p   *Placer
	m   *slowPlacer

	taken     map[Number]bool // used, held from Take, or removed and not given yet
	seen      map[uint64]bool // learned or begun, and not forgotten by the caller
	base, end uint64
	stuck     bool

	dirs, files, held, removed []slowObject
	children                   map[Number]int
	mostDirs                   int
	failed                     int
}

// newSlowWorld has 20 blocks from base on. Most are almost full.
func newSlowWorld(t *testing.T, seed uint64, base uint64, l limits) *slowWorld {
	const blocks = 20
	w := &slowWorld{t: t, rng: rand.New(rand.NewPCG(65, seed)), p: slowNew(t, base+blocks, l), m: newSlowPlacer(base+blocks, l),
		taken: map[Number]bool{0: true, 1: true}, seen: make(map[uint64]bool), base: base, end: base + blocks,
		children: make(map[Number]int), mostDirs: l.dirs + 6}
	for len(w.dirs) < 6 {
		n := slowAt(base, w.rng.IntN(blocks*PerBlock))
		if !w.taken[n] {
			w.taken[n] = true
			w.dirs = append(w.dirs, slowObject{n, n})
		}
	}
	for b := base; b < w.end; b++ {
		free := w.rng.IntN(12)
		if w.rng.IntN(4) == 0 {
			free = w.rng.IntN(80)
		}
		for i := range PerBlock {
			if n := slowAt(b, i); !w.taken[n] && w.rng.IntN(PerBlock) >= free {
				w.taken[n] = true
				dir := w.dirs[w.rng.IntN(len(w.dirs))].n
				w.files = append(w.files, slowObject{n, dir})
				w.children[dir]++
			}
		}
	}
	return w
}

// slowPick takes a random object out of a list.
func slowPick(rng *rand.Rand, list *[]slowObject) slowObject {
	s := *list
	i, last := rng.IntN(len(s)), len(s)-1
	o := s[i]
	s[i] = s[last]
	*list = s[:last]
	return o
}

func (w *slowWorld) learn(block uint64) {
	if block >= w.end {
		return
	}
	var free Mask
	for i := range PerBlock {
		if !w.taken[slowAt(block, i)] {
			free[i/64] |= 1 << (i % 64)
		}
	}
	if block == 0 {
		// The placer must ignore these two bits.
		free[0] |= w.rng.Uint64N(4)
	}
	w.p.Learn(block, free)
	w.m.learn(block, free)
	w.seen[block] = true
}

func (w *slowWorld) forget(block uint64) {
	w.p.Forget(block)
	w.m.forget(block)
	delete(w.seen, block)
}

// take calls Take, and says if it gave a number.
func (w *slowWorld) take(dir Number) bool {
	w.t.Helper()
	want := w.m.choose(dir)
	got, err := w.p.Take(dir)
	if want.err != nil {
		if !errors.Is(err, want.err) || got != 0 {
			w.t.Fatalf("Take(%d) = %d, %v, want 0, %v (ADR 0065 §7)", dir, got, err, want.err)
		}
		w.m.steps[8]++
		w.failed++
		return false
	}
	if err != nil {
		w.t.Fatalf("Take(%d) = %v, want step %d to give a number of block %d (ADR 0065 §7)", dir, err, want.step, want.block)
	}

	// Test 22, by the lists of the caller alone.
	block := uint64(got) / PerBlock
	begins := block == w.end && !w.stuck && block < slowEnd
	if got < 2 || w.taken[got] || !w.seen[block] && !begins {
		w.t.Fatalf("Take(%d) = %d in block %d: used or held %v, block learned or begun %v, want a free number of a block that is (ADR 0065 §15)",
			dir, got, block, w.taken[got], w.seen[block])
	}
	if begins {
		w.end++
		w.seen[block] = true
	}

	if n := w.m.apply(dir, want); got != n {
		w.t.Fatalf("Take(%d) = %d, which is record %d of block %d, want %d, record %d of block %d, by step %d (7: no block can begin) (ADR 0065 §7)",
			dir, got, got%PerBlock, block, n, n%PerBlock, want.block, want.step)
	}
	w.taken[got] = true
	w.children[dir]++
	w.held = append(w.held, slowObject{got, dir})
	return true
}

// settle ends a call that holds a number: with a file, a directory, or an Undo.
func (w *slowWorld) settle() {
	if len(w.held) == 0 {
		return
	}
	o := slowPick(w.rng, &w.held)
	switch k := w.rng.IntN(6); {
	case k < 2:
		w.p.Undo(o.n, o.dir)
		w.m.undo(o.n, o.dir)
		delete(w.taken, o.n)
		w.children[o.dir]--
	case k == 2 && len(w.dirs) < w.mostDirs:
		w.dirs = append(w.dirs, o)
	default:
		w.files = append(w.files, o)
	}
}

// remove removes an object. Its Give comes later, or never if no point has sealed
// the object.
func (w *slowWorld) remove(o slowObject) {
	w.children[o.dir]--
	if w.rng.IntN(2) == 0 {
		w.learn(uint64(o.n) / PerBlock)
	}
	if w.rng.IntN(6) == 0 {
		delete(w.taken, o.n)
		return
	}
	w.removed = append(w.removed, o)
}

func (w *slowWorld) removeDir() {
	// The first directory stays, and so do all that are not empty.
	for i := 1; i < len(w.dirs); i++ {
		if o := w.dirs[i]; w.children[o.n] == 0 {
			w.dirs = slices.Delete(w.dirs, i, i+1)
			if o.dir == o.n {
				// One of the first six. It counts as an entry of the first.
				o.dir = w.dirs[0].n
				w.children[o.dir]++
			}
			w.remove(o)
			return
		}
	}
}

// point gives all numbers that were removed.
func (w *slowWorld) point() {
	for _, o := range w.removed {
		delete(w.taken, o.n)
		w.p.Give(o.n, o.dir)
		w.m.give(o.n, o.dir)
	}
	w.removed = nil
}

// again gives or undoes a number that nobody uses or holds. If its block is known,
// the number is mostly free there already.
func (w *slowWorld) again() {
	dir := w.dirs[w.rng.IntN(len(w.dirs))].n
	for range 200 {
		n := slowAt(w.base+w.rng.Uint64N(w.end-w.base), w.rng.IntN(PerBlock))
		if w.taken[n] {
			continue
		}
		if w.rng.IntN(2) == 0 {
			w.p.Give(n, dir)
			w.m.give(n, dir)
		} else {
			w.p.Undo(n, dir)
			w.m.undo(n, dir)
		}
		return
	}
}

// junk makes calls that must have no effect. The model does not see them.
func (w *slowWorld) junk() {
	dir, n := w.dirs[0].n, w.dirs[w.rng.IntN(len(w.dirs))].n
	all := Mask{math.MaxUint64, math.MaxUint64, math.MaxUint64, math.MaxUint64}
	for _, bad := range []Number{0, 1, MaxNumber + 1, math.MaxUint64} {
		w.p.Give(bad, dir)
		w.p.Undo(bad, dir)
	}
	for _, bad := range []Number{0, MaxNumber + 1, math.MaxUint64} {
		w.p.Give(n, bad)
		w.p.Undo(n, bad)
	}
	for _, bad := range []uint64{w.end, w.end + 1, slowEnd, 1<<56 + w.base, math.MaxUint64} {
		w.p.Learn(bad, all)
		w.p.Forget(bad)
	}
	for _, bad := range []Number{0, 1, 255, slowAt(w.base, 1), slowAt(w.end+1, 0), math.MaxUint64 - 255} {
		w.p.NoGrowth(bad)
	}
}

func (w *slowWorld) step() {
	w.t.Helper()
	random := func() uint64 { return w.base + w.rng.Uint64N(w.end-w.base) }
	switch k := w.rng.IntN(22); {
	case k < 6:
		dir := w.dirs[w.rng.IntN(len(w.dirs))].n
		if w.rng.IntN(2) == 0 {
			w.learn(uint64(dir) / PerBlock)
		}
		count := 1 + w.rng.IntN(4)
		if w.rng.IntN(8) == 0 {
			count = 1 + w.rng.IntN(300)
		}
		for range count {
			if !w.take(dir) {
				break
			}
			if w.rng.IntN(6) != 0 {
				w.settle()
			}
		}
	case k < 8:
		w.settle()
	case k < 12:
		count := 1 + w.rng.IntN(6)
		if w.rng.IntN(10) == 0 {
			count = 100 + w.rng.IntN(100)
		}
		for range min(count, len(w.files)) {
			w.remove(slowPick(w.rng, &w.files))
		}
	case k == 12:
		w.removeDir()
	case k < 15:
		w.point()
	case k == 15:
		w.forget(random())
	case k < 19:
		w.learn(random())
	case k < 21:
		w.again()
	default:
		w.junk()
	}
}

// TestPlacerAgainstTheModel covers test 22 of ADR 0065 §15 and all of §7: random
// calls by a caller that keeps its promises, with small limits. Every number, every
// error and every Knows is that of the model.
func TestPlacerAgainstTheModel(t *testing.T) {
	const rounds = 1500
	var steps [9]int
	full, stuck, doubled := 0, 0, 0
	worlds, ran := 0, 0
	for i, l := range []limits{
		{first: 1, common: 1, freed: 1, blocks: 3, dirs: 1, perDir: 1},
		{first: 3, common: 8, freed: 2, blocks: 6, dirs: 3, perDir: 2},
		{first: 5, common: 32, freed: 8, blocks: 10, dirs: 6, perDir: 3},
		{first: 32, common: 32, freed: 8, blocks: 12, dirs: 10, perDir: 8},
	} {
		for j, world := range []struct {
			what     string
			base     uint64
			noGrowth bool
		}{
			{"growth", 0, false},
			{"growth that is stopped", 0, true},
			{"near the end of the numbers", slowEnd - 23, false},
		} {
			worlds++
			t.Run(fmt.Sprintf("%s, %d blocks and %d directories", world.what, l.blocks, l.dirs), func(t *testing.T) {
				w := newSlowWorld(t, uint64(10*i+j), world.base, l)
				for round := range rounds {
					if world.noGrowth && (round == rounds/3 || round == rounds*2/3) {
						// The stored size: at most what the placer has.
						w.end -= w.rng.Uint64N(min(w.end-w.base-10, 4))
						w.stuck = true
						w.p.NoGrowth(slowAt(w.end, 0))
						w.m.noGrowth(w.end)
						for b := range w.seen {
							if b >= w.end {
								delete(w.seen, b)
							}
						}
					}
					w.step()
					for b := w.base; b < w.end+3; b++ {
						if got, want := w.p.Knows(b), w.m.blocks[b] != nil; got != want {
							t.Fatalf("round %d: Knows(%d) = %v, want %v (ADR 0065 §7)", round, b, got, want)
						}
					}
				}
				if w.m.lostBlocks < 10 || w.m.lostDirs < 10 {
					t.Errorf("%d blocks and %d directories were forgotten for memory: this test then shows too little", w.m.lostBlocks, w.m.lostDirs)
				}
				t.Logf("takes by step %v, forgotten for memory %d blocks and %d directories", w.m.steps[1:], w.m.lostBlocks, w.m.lostDirs)
				t.Logf("%d blocks kept only by an old role, %d directories replaced by a Give, %d numbers freed twice", w.m.kept, w.m.swapped,
					w.m.doubled)
				for s, n := range w.m.steps {
					steps[s] += n
				}
				doubled += w.m.doubled
				if world.noGrowth {
					stuck += w.failed
				} else {
					full += w.failed
				}
				ran++
			})
		}
	}
	// With -run, some worlds can be left out. Then the sums say nothing.
	if ran != worlds || t.Failed() {
		return
	}
	for s := 1; s < len(steps); s++ {
		if steps[s] == 0 {
			t.Errorf("no Take ended by step %d (7: no block can begin, 8: an error): this test then shows too little", s)
		}
	}
	if full == 0 || stuck == 0 {
		t.Errorf("%d Takes gave ErrFull and %d gave ErrNoGrowth: this test then shows too little", full, stuck)
	}
	if doubled == 0 {
		t.Error("no Give or Undo was of a number that is free: this test then shows too little")
	}
	t.Logf("all takes by step %v", steps[1:])
}

// slowScript is a fixed case, on a Placer whose end is block 60.
type slowScript struct {
	t *testing.T
	*Placer
}

// slowLimits has the real numbers of steps 3 and 5.
func slowLimits(first, blocks, dirs, perDir int) limits {
	return limits{first: first, common: 32, freed: 8, blocks: blocks, dirs: dirs, perDir: perDir}
}

// learn teaches a block whose records from first to last are free.
func (s slowScript) learn(block uint64, first, last int) {
	var free Mask
	for i := first; i <= last; i++ {
		free[i/64] |= 1 << (i % 64)
	}
	s.Learn(block, free)
}

// full teaches blocks without a free record.
func (s slowScript) full(blocks ...uint64) {
	for _, b := range blocks {
		s.Learn(b, Mask{})
	}
}

func (s slowScript) takes(dir Number, want ...Number) {
	s.t.Helper()
	for i, n := range want {
		if got, err := s.Take(dir); err != nil || got != n {
			s.t.Fatalf("Take %d of %d for directory %d = %d (record %d of block %d), %v, want %d (record %d of block %d) (ADR 0065 §7)", i+1,
				len(want), dir, got, got%PerBlock, got/PerBlock, err, n, n%PerBlock, n/PerBlock)
		}
	}
}

func (s slowScript) knows(want bool, blocks ...uint64) {
	s.t.Helper()
	for _, b := range blocks {
		if got := s.Knows(b); got != want {
			s.t.Errorf("Knows(%d) = %v, want %v (ADR 0065 §7)", b, got, want)
		}
	}
}

// slowRun is the records from first to last of a block, and then more of them.
func slowRun(block uint64, first, last int, more ...int) []Number {
	var s []Number
	for i := first; i <= last; i++ {
		s = append(s, slowAt(block, i))
	}
	for _, i := range more {
		s = append(s, slowAt(block, i))
	}
	return s
}

// TestPlacerDetails covers "The same rule in detail" of ADR 0065 §7, where it needs
// small limits. d, e and f are directories, each in a block that nobody taught.
func TestPlacerDetails(t *testing.T) {
	d, e, f := slowAt(1, 0), slowAt(2, 0), slowAt(3, 0)
	// current makes block 20 or another one the current block of a directory by step 3.
	// It then has the free records 1 to 10.
	current := func(s slowScript, block uint64, dir Number) {
		s.t.Helper()
		s.learn(block, 0, 9)
		s.Give(slowAt(block, 10), dir)
		s.takes(dir, slowAt(block, 0))
	}
	for _, tc := range []struct {
		what string
		l    limits
		run  func(s slowScript)
	}{
		{"a count is never below 0", slowLimits(2, 8, 1, 8), func(s slowScript) {
			s.takes(d, slowAt(60, 0))
			s.takes(e, slowAt(60, 1)) // d is forgotten
			s.full(50)
			s.Give(slowAt(50, 9), d) // d begins again, with a count of 0
			s.Undo(slowAt(60, 0), d)
			s.takes(d, slowAt(60, 0), slowAt(60, 2), slowAt(61, 0))
		}},
		{"a take in the own block follows nothing, and a forgotten directory begins again", slowLimits(32, 8, 1, 8), func(s slowScript) {
			current(s, 20, d)
			s.learn(2, 5, 5)
			s.takes(e, slowAt(2, 5))
			s.takes(d, slowAt(20, 1))
			s.Give(slowAt(40, 1), e) // in a block that is not known
			s.takes(d, slowAt(20, 2))
			s.takes(e, slowAt(60, 0)) // d is forgotten
			s.takes(d, slowAt(60, 1))
		}},
		{"an undo follows nothing", slowLimits(32, 8, 1, 8), func(s slowScript) {
			s.takes(e, slowAt(60, 0))
			current(s, 20, d) // e is forgotten
			s.Undo(slowAt(60, 0), e)
			s.takes(d, slowAt(20, 1))
		}},
		{"a take in the own block uses the directory", slowLimits(32, 8, 2, 8), func(s slowScript) {
			current(s, 20, d)
			current(s, 30, e)
			s.learn(1, 5, 5)
			s.takes(d, slowAt(1, 5))
			s.takes(f, slowAt(60, 0)) // e is forgotten
			s.takes(d, slowAt(20, 1))
		}},
		{"a give uses the directory", slowLimits(32, 8, 2, 8), func(s slowScript) {
			current(s, 20, d)
			current(s, 30, e)
			s.Give(slowAt(20, 200), d)
			s.takes(f, slowAt(60, 0)) // e is forgotten
			s.takes(d, slowAt(20, 1))
		}},
		{"Knows and a learn of a known block use nothing", slowLimits(32, 3, 1, 8), func(s slowScript) {
			s.full(10, 11, 12)
			s.knows(true, 10)
			s.full(10, 13)
			s.knows(false, 10)
			s.knows(true, 11, 12, 13)
		}},
		{"a give uses the block", slowLimits(32, 3, 1, 8), func(s slowScript) {
			s.full(10, 11, 12)
			s.Give(slowAt(10, 9), d)
			s.full(13)
			s.knows(false, 11)
			s.knows(true, 10, 12, 13)
		}},
		{"a take and an undo use the block", slowLimits(32, 3, 1, 8), func(s slowScript) {
			s.NoGrowth(slowAt(60, 0))
			s.learn(10, 1, 1)
			s.full(11, 12)
			s.takes(d, slowAt(10, 1))
			s.full(13)
			s.knows(false, 11)
			s.knows(true, 10, 12, 13)
			s.Undo(slowAt(10, 1), d)
			s.full(14, 15)
			s.knows(false, 12, 13)
			s.knows(true, 10, 14, 15)
		}},
		{"no current block and no shared one is forgotten for memory", slowLimits(2, 3, 1, 8), func(s slowScript) {
			s.takes(d, slowAt(60, 0))
			current(s, 20, d)
			s.full(21, 22)
			s.knows(false, 21)
			s.knows(true, 60, 20, 22)
		}},
		{"a take chooses before it makes room", slowLimits(2, 8, 1, 8), func(s slowScript) {
			s.learn(20, 0, 39)
			s.Give(slowAt(20, 40), d)
			s.takes(d, slowAt(20, 0))
			// Block 20 is current until d is forgotten in the first of these.
			s.takes(e, slowAt(60, 0), slowAt(60, 1), slowAt(20, 1))
		}},
		{"room for the directory comes before room for the block", slowLimits(32, 3, 1, 8), func(s slowScript) {
			current(s, 20, d)
			s.full(21, 22)
			s.takes(e, slowAt(60, 0))
			s.knows(false, 20)
			s.knows(true, 21, 22, 60)
		}},
		{"the old shared block has its role while room is made", slowLimits(32, 3, 1, 8), func(s slowScript) {
			s.learn(20, 0, 31)
			s.takes(d, slowRun(20, 0, 31)...)
			s.full(21, 22)
			// Block 20 is full and was used longest ago.
			s.takes(e, slowAt(60, 0))
			s.knows(false, 21)
			s.knows(true, 20, 22, 60)
		}},
		{"the old current block has its role while room is made", slowLimits(1, 3, 1, 8), func(s slowScript) {
			current(s, 20, d)
			s.takes(d, slowRun(20, 1, 10)...)
			s.full(21, 22)
			s.takes(d, slowAt(60, 0))
			s.knows(false, 21)
			s.knows(true, 20, 22, 60)
		}},
		{"a give forgets the object before it makes room", slowLimits(32, 8, 2, 8), func(s slowScript) {
			current(s, 20, d)
			s.full(50)
			n := slowAt(50, 7)
			s.Give(slowAt(50, 9), n) // n is followed, and d was used longest ago
			s.Give(n, f)
			s.takes(d, slowAt(20, 1))
		}},
		{"a give of a free number makes the block the newest", slowLimits(32, 8, 1, 2), func(s slowScript) {
			s.learn(20, 0, 8)
			s.learn(30, 0, 8)
			s.Give(slowAt(20, 10), d)
			s.Give(slowAt(30, 10), d)
			s.Give(slowAt(20, 10), d)
			s.takes(d, slowRun(20, 0, 8, 10)...)
			s.takes(d, slowAt(30, 0))
		}},
		{"a give and an undo of a free number use the block", slowLimits(32, 3, 1, 8), func(s slowScript) {
			s.full(10)
			s.Give(slowAt(10, 9), d)
			s.full(11, 12)
			s.Give(slowAt(10, 9), d)
			s.full(13)
			s.knows(false, 11)
			s.knows(true, 10, 12, 13)
			s.Undo(slowAt(10, 9), d)
			s.full(14, 15)
			s.knows(false, 12, 13)
			s.knows(true, 10, 14, 15)
		}},
		{"an undo of a free number lowers the count", slowLimits(2, 8, 1, 8), func(s slowScript) {
			s.takes(d, slowAt(60, 0), slowAt(60, 1))
			s.Undo(slowAt(60, 1), d)
			s.Undo(slowAt(60, 1), d)
			s.takes(d, slowAt(60, 1), slowAt(60, 2), slowAt(61, 0))
		}},
		{"a take that fails changes nothing", slowLimits(32, 4, 1, 8), func(s slowScript) {
			s.NoGrowth(slowAt(60, 0))
			current(s, 20, d)
			s.takes(d, slowRun(20, 1, 10)...)
			if n, err := s.Take(e); n != 0 || !errors.Is(err, ErrNoGrowth) {
				s.t.Fatalf("Take without a free record = %d, %v, want 0, ErrNoGrowth (ADR 0065 §7)", n, err)
			}
			s.learn(21, 0, 1)
			s.Undo(slowAt(20, 4), d)
			// Without its current block, d would get a number of block 21.
			s.takes(d, slowAt(20, 4))
		}},
		{"a new give makes the block the newest", slowLimits(32, 8, 1, 2), func(s slowScript) {
			s.learn(20, 0, 8)
			s.learn(30, 0, 8)
			s.Give(slowAt(20, 10), d)
			s.Give(slowAt(30, 10), d)
			s.Give(slowAt(20, 11), d)
			s.takes(d, slowAt(20, 0))
		}},
		{"a block leaves the list if enough newer ones come", slowLimits(32, 8, 1, 2), func(s slowScript) {
			for _, b := range []uint64{20, 30, 40} {
				s.learn(b, 0, 7)
				s.Give(slowAt(b, 10), d)
			}
			s.takes(d, slowRun(40, 0, 7, 10)...)
			s.takes(d, slowRun(30, 0, 7, 10)...)
			s.takes(d, slowAt(60, 0))
		}},
		{"a block is in the list once", slowLimits(32, 8, 1, 2), func(s slowScript) {
			s.learn(20, 0, 7)
			s.learn(30, 0, 7)
			s.Give(slowAt(20, 10), d)
			s.Give(slowAt(30, 10), d)
			s.Give(slowAt(30, 11), d)
			s.takes(d, slowRun(30, 0, 7, 10, 11)...)
			s.takes(d, slowAt(20, 0))
		}},
		{"a block stays in the list when it becomes current", slowLimits(32, 8, 2, 2), func(s slowScript) {
			current(s, 20, d)
			s.takes(d, slowRun(20, 1, 10)...)
			current(s, 30, d)
			s.takes(d, slowRun(30, 1, 10)...)
			for i := range 8 {
				s.Give(slowAt(20, i), e)
			}
			s.takes(d, slowAt(20, 0))
		}},
		{"a block that is forgotten for memory leaves the list", slowLimits(32, 3, 1, 8), func(s slowScript) {
			s.learn(20, 0, 9)
			s.Give(slowAt(20, 10), d)
			s.full(21, 22, 23)
			s.knows(false, 20)
			s.learn(20, 0, 10)
			s.takes(d, slowAt(60, 0))
		}},
	} {
		t.Run(tc.what, func(t *testing.T) {
			tc.run(slowScript{t, slowNew(t, 60, tc.l)})
		})
	}
}
