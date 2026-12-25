package dir

// Spec: ADR 0066 §12 (tests 6, 7, 8, 14 and 24), §3 (the shape, and the worst that
// names can do), §4 (the row of 10^6 entries) and §11 (After, Group and Splice).
//
// A modelRun is a history: batches of changes, made from a seed. The tests here judge
// Splice, After and Group with it, and those of Check run the same histories.

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"

	"strata/internal/vfs"
)

// modelRun is a history of a directory that begins empty.
type modelRun struct {
	what    string // with the seed
	l       limits
	h       fakeHasher
	batches [][]Change
}

// modelGen draws the changes of a history.
type modelGen struct {
	*rand.Rand
	m         *cutMaker
	low, high int              // the sizes of the entries
	slots     []uint64         // the cookies that the history uses
	there     map[uint64]Entry // what the directory holds now
}

func modelNewGen(seed uint64, low, high int) *modelGen {
	return &modelGen{Rand: rand.New(rand.NewPCG(seed, 67)), m: cutNewMaker(), low: low, high: high, there: map[uint64]Entry{}}
}

// hashes draws n hashes of r. They ascend, and there are fewer if some are equal.
func (g *modelGen) hashes(r Range, n int) []uint64 {
	set := map[uint64]bool{}
	for range n {
		set[max(r.Start|g.Uint64()&(uint64(1)<<r.Bits-1), 1)] = true
	}
	return slices.Sorted(maps.Keys(set))
}

// group adds n cookies with one hash, whose c are below most.
func (g *modelGen) group(hash uint64, n, most int) {
	for _, c := range g.Perm(most)[:n] {
		g.slots = append(g.slots, hash<<7|uint64(c))
	}
}

func (g *modelGen) entry(cookie uint64) Entry {
	e := g.m.entry(cookie>>7, cookie&127, g.low+g.IntN(g.high-g.low+1))
	e.Type = []vfs.FileType{vfs.TypeReg, vfs.TypeDir, vfs.TypeLnk}[g.IntN(3)]
	return e
}

// draw gives at most n changes, ascending. The others are how probable it is that a free
// cookie gets an entry, and that a used one loses it or gets another.
func (g *modelGen) draw(n int, add, remove, replace float64) []Change {
	var changes []Change
	for _, i := range g.Perm(len(g.slots)) {
		if len(changes) == n {
			break
		}
		cookie := g.slots[i]
		old, is := g.there[cookie]
		p := g.Float64()
		switch {
		case !is && p < add:
			changes = append(changes, Change{Cookie: cookie, New: g.entry(cookie)})
		case is && p < remove:
			changes = append(changes, Change{Cookie: cookie, Old: old})
		case is && p < remove+replace:
			now := g.entry(cookie)
			if g.IntN(2) == 0 {
				now.Name = old.Name
				now.Number = old.Number + 1
			}
			changes = append(changes, Change{Cookie: cookie, Old: old, New: now})
		}
	}
	return cutBatch(changes)
}

// modelTake makes the changes in a map from the cookie to the entry.
func modelTake(there map[uint64]Entry, changes []Change) {
	for _, c := range changes {
		if c.New == (Entry{}) {
			delete(there, c.Cookie)
		} else {
			there[c.Cookie] = c.New
		}
	}
}

func modelSorted(there map[uint64]Entry) []Entry {
	return slices.SortedFunc(maps.Values(there), func(a, b Entry) int { return cmp.Compare(a.Cookie, b.Cookie) })
}

// history adds names in batches of the sizes in grow, of which the last one comes again
// until every cookie has an entry. Then it makes some mixed batches of 1 to 1,000 changes,
// and then removes names until each number of left is reached.
func (g *modelGen) history(grow []int, mixed int, left []int) [][]Change {
	var batches [][]Change
	step := func(changes []Change) {
		if len(changes) > 0 {
			modelTake(g.there, changes)
			batches = append(batches, changes)
		}
	}
	for _, n := range grow {
		step(g.draw(n, 1, 0, 0))
	}
	for len(g.there) < len(g.slots) {
		step(g.draw(grow[len(grow)-1], 1, 0, 0))
	}
	for range mixed {
		n := 1 + g.IntN([]int{1, 10, 100, 1000}[g.IntN(4)])
		odds := [][3]float64{{0.9, 0.1, 0.2}, {0.3, 0.5, 0.3}, {0.5, 0.5, 0.5}}[g.IntN(3)]
		step(g.draw(n, odds[0], odds[1], odds[2]))
	}
	for _, n := range left {
		for len(g.there) > n {
			step(g.draw(min(1000, len(g.there)-n), 0, 1, 0))
		}
	}
	return batches
}

// modelState is a directory of one form, for limits of 100 bytes and 3 children.
type modelState struct {
	name    string
	depth   uint32
	entries []Entry
}

func modelStates(m *cutMaker) []modelState {
	pairs := m.pairs(0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12)
	some := func(places ...int) []Entry {
		var entries []Entry
		for _, p := range places {
			entries = append(entries, pairs[2*p], pairs[2*p+1])
		}
		return entries
	}
	return []modelState{
		{"Empty", 0, nil},
		{"Inline", 0, []Entry{m.entry(cutAt(3), 0, 30)}},
		{"Leaf", 0, some(4)},
		{"Tree of depth 1", 1, some(0, 4, 8)},
		{"Tree of depth 2", 2, some(0, 2, 4, 8, 10, 12)},
		{"Tree of depth 3", 3, some(0, 1, 2, 3, 4, 5, 6, 7)},
	}
}

// modelForms goes from each form, and each depth, to each other one in one batch.
func modelForms() []modelRun {
	m := cutNewMaker()
	var runs []modelRun
	states := modelStates(m)
	for i, from := range states {
		for j, to := range states {
			if i == j {
				continue
			}
			run := modelRun{what: from.name + " to " + to.name, l: limits{leaf: 100, node: 3, group: 2}, h: m.h}
			if len(from.entries) > 0 {
				run.batches = append(run.batches, cutBatch(cutAdd(from.entries...)))
			}
			run.batches = append(run.batches, cutDiff(from.entries, to.entries))
			runs = append(runs, run)
		}
	}
	return runs
}

// modelHistories is the histories of test 6 that TestSpliceRandom does not have: batches
// of up to 1,000 changes, the real limits, and groups of up to GroupMax names. A leaf
// always holds a whole group of the longest entries (§12).
func modelHistories() []modelRun {
	runs := modelForms()
	grow, left := []int{1, 2, 5, 30, 1000}, []int{600, 100, 20, 4, 1, 0}
	for seed := uint64(1); seed <= 2; seed++ {
		g := modelNewGen(seed, 19, 100)
		for _, hash := range g.hashes(Whole(), 900) {
			g.group(hash, 1+g.IntN(3), 3)
		}
		runs = append(runs, modelRun{
			what:    fmt.Sprintf("small limits, seed %d", seed),
			l:       limits{leaf: 300, node: 20, group: 3},
			h:       g.m.h,
			batches: g.history(grow, 5, left),
		})

		g = modelNewGen(10+seed, 19, 24)
		for i, hash := range g.hashes(Whole(), 40) {
			n := 2 + g.IntN(GroupMax-1)
			if i == 0 {
				n = GroupMax
			}
			g.group(hash, n, GroupMax)
		}
		runs = append(runs, modelRun{
			what:    fmt.Sprintf("large groups, seed %d", 10+seed),
			l:       limits{leaf: 24 * GroupMax, node: 8, group: GroupMax},
			h:       g.m.h,
			batches: g.history(grow, 5, left),
		})

		g = modelNewGen(20+seed, 19, 273)
		for i, hash := range g.hashes(Whole(), 3000) {
			n := 1
			if i%250 == 0 {
				n = 2 + g.IntN(GroupMax-1)
			}
			g.group(hash, n, GroupMax)
		}
		runs = append(runs, modelRun{
			what:    fmt.Sprintf("the real limits, seed %d", 20+seed),
			l:       realLimits(),
			h:       g.m.h,
			batches: g.history(grow, 5, left),
		})
	}
	return runs
}

// modelNarrowRange is a range of 2^bits hashes. The seed says where it is.
func modelNarrowRange(g *modelGen, bits uint8) Range {
	return Range{Start: g.Uint64() >> 8 >> bits << bits, Bits: bits}
}

// modelEnds is the first and the last hash of r, which are one hash for bits 0. With 128
// names of 273 bytes each, the two do not fit in one leaf of the real limits.
func modelEnds(r Range) []uint64 {
	return slices.Compact([]uint64{max(r.Start, 1), max(r.Start+uint64(1)<<r.Bits-1, 1)})
}

// modelNarrow is the histories of test 8: all names of a directory are in one range of
// 2^bits hashes, for each bits from 0 to 55.
func modelNarrow() []modelRun {
	var runs []modelRun
	for bits := range uint8(56) {
		seed := 100 + uint64(bits)
		g := modelNewGen(seed, 19, 100)
		for _, hash := range g.hashes(modelNarrowRange(g, bits), 60) {
			g.group(hash, 1+g.IntN(3), 3)
		}
		runs = append(runs, modelRun{
			what:    fmt.Sprintf("bits %d, small limits, seed %d", bits, seed),
			l:       limits{leaf: 300, node: 12, group: 3},
			h:       g.m.h,
			batches: g.history([]int{20, 1, 1000}, 1, []int{10, 0}),
		})

		seed += 100
		g = modelNewGen(seed, 19, 24)
		for _, hash := range g.hashes(modelNarrowRange(g, bits), 10) {
			g.group(hash, 2+g.IntN(GroupMax-1), GroupMax)
		}
		runs = append(runs, modelRun{
			what:    fmt.Sprintf("bits %d, large groups, seed %d", bits, seed),
			l:       limits{leaf: 24 * GroupMax, node: 8, group: GroupMax},
			h:       g.m.h,
			batches: g.history([]int{300, 1, 1000}, 1, []int{40, 0}),
		})

		seed += 100
		g = modelNewGen(seed, 273, 273)
		for _, hash := range modelEnds(modelNarrowRange(g, bits)) {
			g.group(hash, GroupMax, GroupMax)
		}
		runs = append(runs, modelRun{
			what:    fmt.Sprintf("bits %d, the real limits, seed %d", bits, seed),
			l:       realLimits(),
			h:       g.m.h,
			batches: g.history([]int{1000}, 0, []int{130, 0}),
		})
	}
	return runs
}

// modelRead is test 7: the directory, read by After from 0 and by Group, is want. Group
// looks at each hash that has an entry, or at an even part of them if there are many, and
// at names that the changes took away.
func modelRead(t *testing.T, w *cutDir, h fakeHasher, want []Entry, changes []Change) {
	t.Helper()
	var got []Entry
	for cookie, pages := uint64(0), 0; ; pages++ {
		if pages > len(want) {
			t.Fatalf("%s: ADR 0066 §11: After gave %d pages for %d entries, and does not end", w.hint, pages, len(want))
		}
		page, err := w.d.After(w.ctx, w.root, cookie)
		if err != nil {
			t.Fatalf("%s: ADR 0066 §11: After of %#x = %v, want no error", w.hint, cookie, err)
		}
		got = append(got, page.Entries...)
		if page.Through == LastCookie {
			break
		}
		if page.Through <= cookie {
			t.Fatalf("%s: ADR 0066 §11: Through is %#x after the cookie %#x", w.hint, page.Through, cookie)
		}
		cookie = page.Through
	}
	if !slices.Equal(got, want) {
		t.Fatalf("%s: ADR 0066 §12: After lists %d entries that are not the %d of the model", w.hint, len(got), len(want))
	}

	groups := map[uint64][]Entry{}
	var names []string
	for _, e := range want {
		hash := e.Cookie >> 7
		if len(groups[hash]) == 0 {
			names = append(names, e.Name)
		}
		groups[hash] = append(groups[hash], e)
	}
	most := 300
	if w.l.leaf == LeafBytes {
		most = 40
	}
	each := (len(names) + most - 1) / most
	look := func(name string) {
		t.Helper()
		group, err := w.d.Group(w.ctx, w.root, name)
		if err != nil {
			t.Fatalf("%s: ADR 0066 §11: Group of %q = %v, want no error", w.hint, name, err)
		}
		if hash := h[name]; !slices.Equal(group, groups[hash]) {
			t.Fatalf("%s: ADR 0066 §12: Group of %q has %d entries that are not the %d of the model", w.hint, name, len(group), len(groups[hash]))
		}
	}
	for i := len(changes) % max(each, 1); i < len(names); i += each {
		look(names[i])
	}
	gone := 0
	for _, c := range changes {
		if c.Old != (Entry{}) && c.Old.Name != c.New.Name && gone < 20 {
			gone++
			look(c.Old.Name)
		}
	}
}

// modelFollow makes a history, and judges the directory after each batch. splice compares
// the root, the blocks and the fetches with the second builder.
func modelFollow(t *testing.T, run modelRun) {
	t.Helper()
	w := cutNew(t, run.what, run.l, run.h, nil)
	want := map[uint64]Entry{}
	for i, changes := range run.batches {
		w.hint = fmt.Sprintf("%s, batch %d with %d changes", run.what, i, len(changes))
		list := w.splice(changes)
		modelTake(want, changes)
		modelRead(t, w, run.h, modelSorted(want), changes)
		if len(changes) == 1 && changes[0].Old == (Entry{}) {
			for level, n := range cutLevels(list) {
				if n > 16 {
					t.Errorf("%s: ADR 0066 §3: one new name makes %d blocks of level %d, want at most 16", w.hint, n, level)
				}
			}
		}
	}
	if w.root != (Root{}) && len(want) == 0 {
		t.Errorf("%s: ADR 0066 §2: a directory without entries has the root %s, want the zero Root", w.hint, cutShow(w.root))
	}
}

// TestModelStates holds that the forms of modelForms are what their names say.
func TestModelStates(t *testing.T) {
	m := cutNewMaker()
	for _, s := range modelStates(m) {
		w := cutNew(t, s.name, limits{leaf: 100, node: 3, group: 2}, m.h, s.entries)
		if w.root.Depth != s.depth {
			t.Errorf("the case %q has the depth %d, want %d", s.name, w.root.Depth, s.depth)
		}
		if inline := w.root.Inline != ([InlineSize]byte{}); inline != (s.name == "Inline") {
			t.Errorf("the case %q has the root %s", s.name, cutShow(w.root))
		}
	}
}

// modelFullGroup is the most hashes that a history holds at one time while one of them has
// GroupMax names. It is 0 if no group is ever full.
func modelFullGroup(run modelRun) int {
	most := 0
	there := map[uint64]Entry{}
	for _, changes := range run.batches {
		modelTake(there, changes)
		groups := map[uint64]int{}
		full := false
		for cookie := range there {
			groups[cookie>>7]++
			full = full || groups[cookie>>7] == GroupMax
		}
		if full {
			most = max(most, len(groups))
		}
	}
	return most
}

// TestModelHistories is tests 6 and 7.
func TestModelHistories(t *testing.T) {
	full := 0
	for _, run := range modelHistories() {
		if strings.HasPrefix(run.what, "large groups") {
			full++
			if n := modelFullGroup(run); n < 30 {
				t.Errorf("%s: a group of %d names was there among %d hashes at most, want 30 or more", run.what, GroupMax, n)
			}
		}
		t.Run(run.what, func(t *testing.T) { modelFollow(t, run) })
	}
	if full == 0 {
		t.Error("no history has large groups, so the test shows too little")
	}
}

// TestModelNarrow is test 8: a split ends, and the depth stays in its limit. blocksOf, in
// splice, gives each node of the small limits to the decoder.
func TestModelNarrow(t *testing.T) {
	for _, run := range modelNarrow() {
		t.Run(run.what, func(t *testing.T) { modelFollow(t, run) })
	}
}

// TestModelNarrowNode is the rest of test 8: DecodeNode, with the real limits, accepts a
// top node whose children are all in one half of its range.
func TestModelNarrowNode(t *testing.T) {
	for bits := uint8(1); bits <= 55; bits++ {
		seed := 400 + uint64(bits)
		g := modelNewGen(seed, 273, 273)
		for _, hash := range modelEnds(modelNarrowRange(g, bits)) {
			g.group(hash, GroupMax, GroupMax)
		}
		modelTake(g.there, g.draw(len(g.slots), 1, 0, 0))
		root, blocks := build(modelSorted(g.there), realLimits())
		if root.Depth != 1 {
			t.Fatalf("bits %d, seed %d: the case has the depth %d, want 1", bits, seed, root.Depth)
		}
		want := Expect{Level: 1, Range: Whole(), Top: true, Sum: Sum{Nodes: 2, Bytes: root.Size, Count: root.Count}}
		children, err := DecodeNode(blocks[cutRef(1, root.Name)], want)
		if err != nil {
			t.Errorf("bits %d, seed %d: ADR 0066 §9: DecodeNode = %v, want no error", bits, seed, err)
			continue
		}
		if len(children) != 2 {
			t.Fatalf("bits %d, seed %d: the case has %d leaves, want 2", bits, seed, len(children))
		}
		// A range of at most 2^55 hashes is in one half of Ω, so its two halves are too.
		if children[0].Range.Start>>55 != children[1].Range.Start>>55 {
			t.Errorf("bits %d, seed %d: the case has a child in each half of Ω, want both in one: %+v", bits, seed, children)
		}
	}
}

// TestModelWorstSplit is the first row of "The worst that names can do" (§3). Beside each
// halving on the way to the other names there is one name of 19 bytes. A name of 273
// bytes is then only paid for by 15 leaves of their own.
func TestModelWorstSplit(t *testing.T) {
	m := cutNewMaker()
	var entries []Entry
	for k := 1; k <= 15; k++ {
		entries = append(entries, m.entry(uint64(1)<<(56-k), 0, 19))
	}
	for hash := uint64(1); hash <= 238; hash++ {
		entries = append(entries, m.entry(hash, 0, 273))
	}
	entries = append(entries, m.entry(239, 0, 261))
	w := cutNew(t, "a full leaf", realLimits(), m.h, entries)
	if w.root.Size != LeafBytes || w.root.Depth != 0 {
		t.Fatalf("the case has the root %s, want a full leaf", cutShow(w.root))
	}
	more := m.entry(500, 0, 273)
	levels := cutLevels(w.splice(cutAdd(more)))
	if levels[0] != 16 || levels[1] != 1 || w.root.Depth != 1 {
		t.Errorf("ADR 0066 §3: the split makes %d leaves and %d nodes, want 16 and 1", levels[0], levels[1])
	}
	w.splice(cutGone(more))
	if w.root.Depth != 0 {
		t.Errorf("ADR 0066 §3: the root is %s without the name, want the full leaf", cutShow(w.root))
	}
}

// TestModelListing is test 14. The reader takes a part of each page and goes on from the
// last cookie that it took, as a client does. Between two pages the directory changes,
// and in half of the steps the entry of that cookie goes.
func TestModelListing(t *testing.T) {
	removed, stayed := 0, 0
	for seed := uint64(500); seed < 525; seed++ {
		g := modelNewGen(seed, 19, 100)
		for _, hash := range g.hashes(Whole(), 50) {
			g.group(hash, 1+g.IntN(3), 3)
		}
		modelTake(g.there, g.draw(60, 1, 0, 0))
		w := cutNew(t, "", limits{leaf: 300, node: 12, group: 3}, g.m.h, modelSorted(g.there))
		steady := maps.Clone(g.there) // the entries that are there throughout
		seen := map[uint64]Entry{}
		cookie := uint64(0)
		for step := 0; ; step++ {
			w.hint = fmt.Sprintf("seed %d, page %d", seed, step)
			page, err := w.d.After(w.ctx, w.root, cookie)
			if err != nil {
				t.Fatalf("%s: ADR 0066 §11: After of %#x = %v, want no error", w.hint, cookie, err)
			}
			if len(page.Entries) == 0 {
				break
			}
			for _, e := range page.Entries[:1+g.IntN(len(page.Entries))] {
				if e.Cookie <= cookie {
					t.Fatalf("%s: ADR 0066 §11: the cookie %#x comes after %#x, so a name can come twice", w.hint, e.Cookie, cookie)
				}
				cookie = e.Cookie
				seen[cookie] = e
			}
			changes := cutWithout(g.draw(1+g.IntN(12), 0.4, 0.3, 0.3), func(c Change) bool { return c.Cookie == cookie })
			if g.IntN(2) == 0 {
				changes = cutBatch(changes, cutGone(seen[cookie]))
				removed++
			} else {
				stayed++
			}
			if len(changes) == 0 {
				continue
			}
			modelTake(g.there, changes)
			for _, c := range changes {
				delete(steady, c.Cookie)
			}
			w.splice(changes)
		}
		for _, e := range modelSorted(steady) {
			if seen[e.Cookie] != e {
				t.Errorf("seed %d: ADR 0066 §12: the entry %#x was there throughout, and did not come", seed, e.Cookie)
			}
		}
	}
	if removed == 0 || stayed == 0 {
		t.Errorf("the last entry went %d times and stayed %d times, so the test shows too little", removed, stayed)
	}
}

const (
	modelNames        = 1000000
	modelStep  uint64 = 1 << 56 / modelNames
)

// modelSpread is a Hasher for a directory of 10^6 names. It needs no table, and gives the
// names n…0, n…1 and so on ascending hashes, so nothing must be sorted. The names x…0,
// x…1 and so on are anywhere between them.
type modelSpread struct{}

func (modelSpread) DirHash(name string) uint64 {
	n := uint64(0)
	for _, digit := range []byte(name[1:]) {
		n = n*10 + uint64(digit-'0')
	}
	mixed := (n + 1) * 0x9e3779b97f4a7c15
	mixed ^= mixed >> 32
	if name[0] == 'x' {
		return mixed>>8 | 1
	}
	return n*modelStep + 1 + mixed%(modelStep-1)
}

// TestModelMillion is test 24, with names of 20 bytes as in §4. The second builder makes
// the directory once.
func TestModelMillion(t *testing.T) {
	var h modelSpread
	name := []byte("n0000000000000000000")
	text := make([]byte, 0, modelNames*len(name))
	for range modelNames {
		text = append(text, name...)
		for at := len(name) - 1; ; at-- {
			if name[at] < '9' {
				name[at]++
				break
			}
			name[at] = '0'
		}
	}
	all := string(text)
	entries := make([]Entry, modelNames)
	for i := range entries {
		one := all[i*len(name) : (i+1)*len(name)]
		entries[i] = Entry{Cookie: h.DirHash(one) << 7, Number: 2 + uint64(i), Type: vfs.TypeReg, Name: one}
	}
	root, blocks := build(entries, realLimits())
	if root.Depth != 1 || root.Count != modelNames || len(blocks) != 1025 {
		t.Fatalf("ADR 0066 §4: depth %d, count %d and %d blocks, want 1, %d, and 1,024 leaves with one node", root.Depth, root.Count, len(blocks), modelNames)
	}

	f := newFakeBlocks()
	f.blocks = blocks // without a copy of 38 MB
	d, err := New(f, h)
	if err != nil {
		t.Fatalf("New = %v, want no error", err)
	}
	asked := func() int {
		n := 0
		for _, times := range f.fetched() {
			n += times
		}
		return n
	}
	rng := rand.New(rand.NewPCG(24, 67))
	for range 200 {
		i := rng.IntN(modelNames)
		f.reset()
		group, err := d.Group(context.Background(), root, entries[i].Name)
		if err != nil || !slices.Equal(group, entries[i:i+1]) {
			t.Fatalf("ADR 0066 §11: Group of %q = %v, %v, want its entry", entries[i].Name, group, err)
		}
		if n := asked(); n > 2 {
			t.Errorf("ADR 0066 §12: Group of %q took %d fetches, want at most 2", entries[i].Name, n)
		}
	}
	for i := range 20 {
		one := fmt.Sprintf("x%019d", i)
		e := Entry{Cookie: h.DirHash(one) << 7, Number: 5, Type: vfs.TypeReg, Name: one}
		f.reset()
		next, list, err := d.Splice(context.Background(), root, cutAdd(e))
		if err != nil {
			t.Fatalf("ADR 0066 §11: Splice of %q = %v, want no error", one, err)
		}
		if n := asked(); len(list) != 2 || n != 2 {
			t.Errorf("ADR 0066 §12: the create of %q makes %d blocks with %d fetches, want 2 and 2", one, len(list), n)
		}
		if next.Depth != 1 || next.Count != root.Count+1 || next.Size != root.Size+38 {
			t.Errorf("ADR 0066 §2: the root after the create of %q is %s", one, cutShow(next))
		}
	}
}
