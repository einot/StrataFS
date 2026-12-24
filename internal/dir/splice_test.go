package dir

// Spec: ADR 0066 §11 (Splice: its five steps, and the table of what it fetches
// beside the way to a change), §3 (the shape), §2 (the four forms), §7 and §9
// (what an entry may be) and §12 (tests 10, 11, 12 and 22). ADR 0064 §12 has the
// rules for ctx, errors and panics.

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"strata/internal/block"
	"strata/internal/seal"
	"strata/internal/tree"
	"strata/internal/vfs"
)

// cutPatience is how long a held fetch waits for an event that must come. It orders
// nothing: it only ends a test that would hang.
const cutPatience = 10 * time.Second

// cutMaker makes entries whose names have the hash that a test wants.
type cutMaker struct {
	h fakeHasher
	n uint64
}

func cutNewMaker() *cutMaker {
	return &cutMaker{h: fakeHasher{}}
}

// entry is an entry of size bytes with a new name. The size is larger if the name
// would not be new else, which does not happen for 20 bytes in a directed test.
func (m *cutMaker) entry(hash, c uint64, size int) Entry {
	m.n++
	name := strconv.FormatUint(m.n, 36)
	if pad := size - 18 - len(name); pad > 0 {
		name += strings.Repeat("-", pad)
	}
	m.h[name] = hash
	return Entry{Cookie: hash<<7 | c, Number: 1 + m.n, Type: vfs.TypeReg, Name: name}
}

// pair is two entries of 50 bytes with one hash. They fill a leaf of 100 bytes, so
// two pairs are never in one leaf.
func (m *cutMaker) pair(hash uint64) []Entry {
	return []Entry{m.entry(hash, 0, 50), m.entry(hash, 1, 50)}
}

// pairs is a pair in each of the places, as cutAt counts them.
func (m *cutMaker) pairs(places ...uint64) []Entry {
	var entries []Entry
	for _, p := range places {
		entries = append(entries, m.pair(cutAt(p))...)
	}
	return entries
}

// cutAt is a hash in the sixteenth p of Ω, from 0 to 15.
func cutAt(p uint64) uint64 {
	return p<<52 | 1
}

// cutFine is a hash in the part p of 64 equal parts of Ω.
func cutFine(p uint64) uint64 {
	return p<<50 | 1
}

// cutPart is the range p of the 2^k equal parts of Ω.
func cutPart(k uint8, p uint64) Range {
	return Range{Start: p << (56 - k), Bits: 56 - k}
}

// cutHolds reports whether hash is in r.
func cutHolds(r Range, hash uint64) bool {
	return hash>>r.Bits == r.Start>>r.Bits
}

// cutAdd, cutGone and cutSwap are changes: entries that come, entries that go, and
// one entry in the place of another.
func cutAdd(entries ...Entry) []Change {
	var changes []Change
	for _, e := range entries {
		changes = append(changes, Change{Cookie: e.Cookie, New: e})
	}
	return changes
}

func cutGone(entries ...Entry) []Change {
	var changes []Change
	for _, e := range entries {
		changes = append(changes, Change{Cookie: e.Cookie, Old: e})
	}
	return changes
}

func cutSwap(was, is Entry) []Change {
	return []Change{{Cookie: was.Cookie, Old: was, New: is}}
}

// cutNumber is e with another number.
func cutNumber(e Entry) Entry {
	e.Number += 1000
	return e
}

// cutName is e with the name of other, which has the same hash.
func cutName(e, other Entry) Entry {
	e.Name = other.Name
	return e
}

// cutBatch puts changes together, ascending.
func cutBatch(parts ...[]Change) []Change {
	changes := slices.Concat(parts...)
	slices.SortFunc(changes, func(a, b Change) int { return cmp.Compare(a.Cookie, b.Cookie) })
	return changes
}

// cutWithout is changes without those that drop names.
func cutWithout(changes []Change, drop func(Change) bool) []Change {
	return slices.DeleteFunc(slices.Clone(changes), drop)
}

// cutApply is the entries after the changes. Both ascend.
func cutApply(entries []Entry, changes []Change) []Entry {
	var out []Entry
	i := 0
	for _, c := range changes {
		for i < len(entries) && entries[i].Cookie < c.Cookie {
			out = append(out, entries[i])
			i++
		}
		if i < len(entries) && entries[i].Cookie == c.Cookie {
			i++
		}
		if c.New != (Entry{}) {
			out = append(out, c.New)
		}
	}
	return append(out, entries[i:]...)
}

// cutDiff is the changes that lead from one list of entries to another.
func cutDiff(from, to []Entry) []Change {
	byCookie := map[uint64]Change{}
	for _, e := range from {
		byCookie[e.Cookie] = Change{Cookie: e.Cookie, Old: e}
	}
	for _, e := range to {
		c := byCookie[e.Cookie]
		c.Cookie = e.Cookie
		c.New = e
		byCookie[e.Cookie] = c
	}
	var changes []Change
	for _, c := range byCookie {
		if c.Old != c.New {
			changes = append(changes, c)
		}
	}
	return cutBatch(changes)
}

// cutTooDeep reports whether these entries need a fourth level of nodes, for which
// build panics.
func cutTooDeep(entries []Entry, l limits) (deep bool) {
	defer func() {
		deep = recover() != nil
	}()
	build(entries, l)
	return false
}

func cutShow(r Root) string {
	return fmt.Sprintf("size %d, count %d, depth %d, name %x, inline %x", r.Size, r.Count, r.Depth, r.Name, r.Inline)
}

// cutRef is the Ref of a block by its level and its name (§2).
func cutRef(level int, name seal.Name) block.Ref {
	if level == 0 {
		return block.Ref{Kind: seal.KindDirent, Name: name}
	}
	return block.Ref{Kind: seal.KindIndirect, Name: name}
}

// The rows of the table of §11, "What Splice fetches beside the way to a change",
// and the two cases that need no row.
const (
	cutOnWay      = "on the way to a change"
	cutLeafJoined = "a leaf, and the longer range holds other entries too"
	cutLeafGrows  = "a leaf, and the longer range holds nothing else"
	cutLeafInline = "a leaf that holds all that is left, in at most 96 bytes"
	cutNodeJoined = "a node with two or more children, and the longer range holds other children too"
	cutNodeGrows  = "a node with two or more children, and the longer range holds nothing else"
	cutNodeOnly   = "a node with one child"
	cutNoChange   = "no longer range fits"
)

// cutFetched says for each row if the block is fetched: the last column.
var cutFetched = map[string]bool{
	cutOnWay:      true,
	cutLeafJoined: true,
	cutLeafGrows:  false,
	cutLeafInline: true,
	cutNodeJoined: true,
	cutNodeGrows:  false,
	cutNodeOnly:   true,
	cutNoChange:   false,
}

// cutAround is the block of next at the level whose range holds all of r. It is the
// zero fakeBlock if there is none.
func cutAround(next []fakeBlock, level int, r Range) fakeBlock {
	for _, b := range next {
		if b.level == level && b.r.Bits >= r.Bits && cutHolds(b.r, r.Start) {
			return b
		}
	}
	return fakeBlock{}
}

// cutRow finds the row of the table for a block of the old tree. It knows only the
// two trees of the second builder: next is the new one, and root its root.
func cutRow(b fakeBlock, root Root, next []fakeBlock, changes []Change) string {
	for _, c := range changes {
		if cutHolds(b.r, c.Cookie>>7) {
			return cutOnWay
		}
	}
	now := cutAround(next, b.level, b.r)
	switch {
	case b.level == 0 && root.Name == (seal.Name{}):
		// The Inline form. If other leaves are left too, it is also joined with them.
		if int(root.Count) == len(b.entries) {
			return cutLeafInline
		}
		return cutLeafJoined
	case b.level == 0 && len(now.entries) > len(b.entries):
		return cutLeafJoined
	case b.level == 0 && now.r != b.r:
		return cutLeafGrows
	case b.level == 0:
		return cutNoChange
	case len(b.children) == 1 && now.r != b.r:
		// Its range is longer now, or no node of this level is needed any more.
		return cutNodeOnly
	case len(now.children) > len(b.children):
		return cutNodeJoined
	case now.r != b.r:
		return cutNodeGrows
	}
	return cutNoChange
}

// cutDir is a directory under test, with what the second builder says of it.
type cutDir struct {
	t       testing.TB
	hint    string // the seed or the case, in each failure
	ctx     context.Context
	l       limits
	f       *fakeBlocks
	d       *Dirs
	entries []Entry // ascending
	root    Root
	blocks  map[block.Ref][]byte // those of the tree now, and no older ones
	rows    map[string]int       // how often each row of the table was met
}

// cutNew is a directory that holds the entries, which can come in any order.
func cutNew(t testing.TB, hint string, l limits, h Hasher, entries []Entry) *cutDir {
	t.Helper()
	entries = slices.Clone(entries)
	slices.SortFunc(entries, func(a, b Entry) int { return cmp.Compare(a.Cookie, b.Cookie) })
	w := &cutDir{t: t, hint: hint, ctx: context.Background(), l: l, f: newFakeBlocks(), entries: entries, rows: map[string]int{}}
	w.root, w.blocks = build(entries, l)
	w.f.put(w.blocks)
	d, err := newDirs(w.f, h, l)
	if err != nil {
		t.Fatalf("%s: newDirs = %v, want no error", hint, err)
	}
	w.d = d
	return w
}

// tree is the blocks of the directory as it is now.
func (w *cutDir) tree() []fakeBlock {
	w.t.Helper()
	return blocksOf(w.t, w.root, w.blocks, w.l)
}

// at is the block of a level with exactly this range.
func (w *cutDir) at(level int, r Range) fakeBlock {
	w.t.Helper()
	for _, b := range w.tree() {
		if b.level == level && b.r == r {
			return b
		}
	}
	w.t.Fatalf("%s: the case has no block of level %d with the range %+v", w.hint, level, r)
	return fakeBlock{}
}

// asked is how many fetches there were since the last reset.
func (w *cutDir) asked() int {
	n := 0
	for _, times := range w.f.fetched() {
		n += times
	}
	return n
}

// judgeFetches holds that each block of old was fetched once if its row says so, and
// else never, and that nothing else was fetched.
func (w *cutDir) judgeFetches(old []fakeBlock, root Root, next []fakeBlock, changes []Change) {
	w.t.Helper()
	asked := w.f.fetched()
	known := map[block.Ref]bool{}
	for _, b := range old {
		known[b.ref] = true
		row := cutRow(b, root, next, changes)
		w.rows[row]++
		want := 0
		if cutFetched[row] {
			want = 1
		}
		if asked[b.ref] != want {
			w.t.Errorf("%s: ADR 0066 §11: the block of level %d with %+v (%s) was fetched %d times, want %d", w.hint, b.level, b.r, row, asked[b.ref], want)
		}
	}
	for ref, n := range asked {
		if n > 0 && !known[ref] {
			w.t.Errorf("%s: ADR 0066 §11: %v was fetched, and is not in the old tree", w.hint, ref)
		}
	}
}

// splice makes a change that must succeed, and judges all of it: the root, the list,
// the fetches and the arguments. The directory then has the change.
func (w *cutDir) splice(changes []Change) []tree.Block {
	w.t.Helper()
	entries := cutApply(w.entries, changes)
	wantRoot, wantBlocks := build(entries, w.l)
	old, next := w.tree(), blocksOf(w.t, wantRoot, wantBlocks, w.l)

	given := slices.Clone(changes)
	w.f.reset()
	root, list, err := w.d.Splice(w.ctx, w.root, changes)
	if err != nil {
		w.t.Fatalf("%s: ADR 0066 §11: Splice = %v, want no error", w.hint, err)
	}
	if !slices.Equal(changes, given) {
		w.t.Errorf("%s: Splice modified the changes of its caller", w.hint)
	}
	if root != wantRoot {
		w.t.Errorf("%s: ADR 0066 §3: the root is not that of the second builder\n got %s\nwant %s", w.hint, cutShow(root), cutShow(wantRoot))
	}

	place := map[block.Ref]int{}
	for i, b := range list {
		if _, twice := place[b.Ref]; twice {
			w.t.Errorf("%s: ADR 0066 §11: %v is in the list twice", w.hint, b.Ref)
		}
		place[b.Ref] = i
		if _, there := w.blocks[b.Ref]; there {
			w.t.Errorf("%s: ADR 0066 §11: the list has %v, which the old tree has", w.hint, b.Ref)
		}
		plaintext, needed := wantBlocks[b.Ref]
		if !needed {
			w.t.Errorf("%s: ADR 0066 §11: the list has %v, which the new tree does not need", w.hint, b.Ref)
		} else if !bytes.Equal(b.Plaintext, plaintext) {
			w.t.Errorf("%s: ADR 0066 §3: %v has other bytes than that of the second builder", w.hint, b.Ref)
		}
	}
	for ref := range wantBlocks {
		_, listed := place[ref]
		_, there := w.blocks[ref]
		if !listed && !there {
			w.t.Errorf("%s: ADR 0066 §3: the new tree needs %v, which is neither in the list nor in the old tree", w.hint, ref)
		}
	}
	for _, b := range next {
		at, listed := place[b.ref]
		for _, c := range b.children {
			below, too := place[cutRef(b.level-1, c.Name)]
			if listed && too && below > at {
				w.t.Errorf("%s: ADR 0066 §11: the node %v is in the list before its child %x", w.hint, b.ref, c.Name)
			}
		}
	}
	w.judgeFetches(old, wantRoot, next, changes)
	if w.t.Failed() {
		w.t.FailNow()
	}

	w.f.store(list)
	w.entries, w.root, w.blocks = entries, wantRoot, wantBlocks
	return list
}

// refused makes a change that must fail, and returns the error. The directory stays.
func (w *cutDir) refused(changes []Change) error {
	w.t.Helper()
	given := slices.Clone(changes)
	w.f.reset()
	root, list, err := w.d.Splice(w.ctx, w.root, changes)
	if err == nil {
		w.t.Fatalf("%s: ADR 0066 §11: Splice succeeds, want an error", w.hint)
	}
	if root != (Root{}) || len(list) != 0 {
		w.t.Errorf("%s: ADR 0066 §11: after the error %v there are %d blocks and the root %s, want none and the zero Root", w.hint, err, len(list), cutShow(root))
	}
	if !slices.Equal(changes, given) {
		w.t.Errorf("%s: Splice modified the changes of its caller", w.hint)
	}
	return err
}

// TestSpliceRows has one directed case for each row of the table of §11. A pair
// fills a leaf, and the places are sixteenths of Ω.
func TestSpliceRows(t *testing.T) {
	whole := Whole()
	lower := cutPart(1, 0)
	first, second := cutPart(2, 0), cutPart(2, 1)
	cases := []struct {
		name  string
		node  int
		make  func(m *cutMaker) (old []Entry, changes []Change)
		level int
		r     Range
		row   string
	}{
		{"the top node", 4, func(m *cutMaker) ([]Entry, []Change) {
			old := m.pairs(0, 4, 8)
			return old, cutSwap(old[0], cutNumber(old[0]))
		}, 1, whole, cutOnWay},
		{"a new name in a half without children", 4, func(m *cutMaker) ([]Entry, []Change) {
			return m.pairs(0, 4), cutAdd(m.entry(cutAt(8), 0, 30))
		}, 0, first, cutNoChange},
		{"a leaf beside a full one", 4, func(m *cutMaker) ([]Entry, []Change) {
			old := m.pairs(0, 4, 8)
			return old, cutGone(old[0])
		}, 0, second, cutNoChange},
		{"a leaf is joined", 4, func(m *cutMaker) ([]Entry, []Change) {
			a := m.entry(cutAt(0), 0, 45)
			old := append(m.pairs(8, 12), a, m.entry(cutAt(1), 0, 20), m.entry(cutAt(4), 0, 30), m.entry(cutAt(5), 0, 30))
			return old, cutGone(a)
		}, 0, second, cutLeafJoined},
		{"the range of a leaf grows", 4, func(m *cutMaker) ([]Entry, []Change) {
			gone := m.pairs(4)
			return append(m.pairs(0, 8, 12), gone...), cutGone(gone...)
		}, 0, first, cutLeafGrows},
		{"a leaf becomes the only block", 4, func(m *cutMaker) ([]Entry, []Change) {
			gone := m.pairs(8)
			return append(m.pairs(0), gone...), cutGone(gone...)
		}, 0, lower, cutLeafGrows},
		{"a leaf goes into the record", 4, func(m *cutMaker) ([]Entry, []Change) {
			gone := m.pairs(8)
			return append([]Entry{m.entry(cutAt(0), 0, 50)}, gone...), cutGone(gone...)
		}, 0, lower, cutLeafInline},
		{"a node with two children is joined", 3, func(m *cutMaker) ([]Entry, []Change) {
			gone := m.pairs(2)
			return append(m.pairs(0, 4, 6, 8, 12), gone...), cutGone(gone...)
		}, 1, second, cutNodeJoined},
		{"the range of a node with two children grows", 2, func(m *cutMaker) ([]Entry, []Change) {
			gone := m.pairs(4, 6)
			return append(m.pairs(0, 2, 8, 12), gone...), cutGone(gone...)
		}, 1, first, cutNodeGrows},
		{"a node with two children becomes the top", 2, func(m *cutMaker) ([]Entry, []Change) {
			gone := m.pairs(8, 12)
			return append(m.pairs(0, 4), gone...), cutGone(gone...)
		}, 1, lower, cutNodeGrows},
		{"the range of a node with one child grows", 2, func(m *cutMaker) ([]Entry, []Change) {
			gone := m.pairs(4, 6)
			return append(m.pairs(0, 8, 12), gone...), cutGone(gone...)
		}, 1, first, cutNodeOnly},
		{"a node with one child is joined", 2, func(m *cutMaker) ([]Entry, []Change) {
			gone := m.pairs(12)
			return append(m.pairs(0, 8), gone...), cutGone(gone...)
		}, 1, lower, cutNodeOnly},
		{"a node with one child is needed no more", 2, func(m *cutMaker) ([]Entry, []Change) {
			gone := m.pairs(8, 12)
			return append(m.pairs(0), gone...), cutGone(gone...)
		}, 1, lower, cutNodeOnly},
		{"a node with one child, and no longer range fits", 2, func(m *cutMaker) ([]Entry, []Change) {
			old := m.pairs(0, 8, 12)
			return old, cutGone(old[2])
		}, 1, lower, cutNoChange},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			m := cutNewMaker()
			old, changes := c.make(m)
			changes = cutBatch(changes)
			w := cutNew(t, c.name, limits{leaf: 100, node: c.node, group: 2}, m.h, old)
			root, blocks := build(cutApply(w.entries, changes), w.l)
			row := cutRow(w.at(c.level, c.r), root, blocksOf(t, root, blocks, w.l), changes)
			if row != c.row {
				t.Fatalf("the case does not show its row\n got %s\nwant %s", row, c.row)
			}
			w.splice(changes)
		})
	}
}

// TestSpliceForms goes from each form of §2 to each other one, and to the same form
// with other numbers.
func TestSpliceForms(t *testing.T) {
	m := cutNewMaker()
	one := m.entry(cutAt(4), 0, 30)
	two := []Entry{m.entry(cutAt(12), 0, 35), m.entry(cutAt(12), 1, 35)}
	forms := []struct {
		name    string
		entries []Entry
	}{
		{"Empty", nil},
		{"Inline", []Entry{one}},
		{"Leaf", append([]Entry{one}, two...)},
		{"Tree", append(append(m.pairs(0, 8), one), two...)},
	}
	for _, from := range forms {
		for _, to := range forms {
			for _, other := range []bool{false, true} {
				entries := slices.Clone(to.entries)
				for i := range entries {
					if other {
						entries[i] = cutNumber(entries[i])
					}
				}
				changes := cutDiff(from.entries, entries)
				if len(changes) == 0 {
					continue
				}
				name := fmt.Sprintf("%s to %s, other numbers %v", from.name, to.name, other)
				t.Run(name, func(t *testing.T) {
					w := cutNew(t, name, limits{leaf: 100, node: 4, group: 2}, m.h, from.entries)
					w.splice(changes)
				})
			}
		}
	}
}

// TestSpliceNames adds, replaces and removes the names at the edge of what §7 and §9
// allow.
func TestSpliceNames(t *testing.T) {
	names := []string{"...", ".a", " ", "\xff\xfe", strings.Repeat("x", 255)}
	h := fakeHasher{}
	var entries []Entry
	for i, name := range names {
		hash := cutAt(uint64(i))
		h[name] = hash
		entries = append(entries, Entry{Cookie: hash << 7, Number: MaxNumber - uint64(i), Type: vfs.TypeLnk, Name: name})
	}
	w := cutNew(t, "names", realLimits(), h, nil)
	w.splice(cutAdd(entries...))
	last := entries[len(entries)-1]
	dir := last
	dir.Type = vfs.TypeDir
	dir.Number = 2
	w.splice(cutSwap(last, dir))
	w.splice(cutBatch(cutGone(entries[:len(entries)-1]...), cutGone(dir)))
	if w.root != (Root{}) {
		t.Errorf("ADR 0066 §2: a directory without entries has the root %s, want the zero Root", cutShow(w.root))
	}
}

// cutRandom makes random directories and batches. Entries have 19 to 80 bytes, so a
// leaf of 160 bytes holds the two entries that one hash can have.
type cutRandom struct {
	*rand.Rand
	m     *cutMaker
	l     limits
	slots []uint64 // the cookies that a run uses, ascending
}

// cutNewRandom draws the cookies of a run. About half of the hashes are in one
// narrow range, so that ranges with an empty half occur.
func cutNewRandom(seed uint64) *cutRandom {
	g := &cutRandom{Rand: rand.New(rand.NewPCG(seed, 66)), m: cutNewMaker()}
	g.l = limits{leaf: 160, node: 2 + int(seed%4), group: 2}
	narrow := uint8(2 + g.IntN(54))
	mask := uint64(1)<<narrow - 1
	base := g.Uint64() >> 8 &^ mask
	hashes := map[uint64]bool{}
	for range 3 + g.IntN(6*g.l.node) {
		hash := g.Uint64() >> 8
		if g.IntN(2) == 0 {
			hash = base | hash&mask
		}
		hashes[max(hash, 1)] = true
	}
	for hash := range hashes {
		g.slots = append(g.slots, hash<<7, hash<<7|1)
	}
	slices.Sort(g.slots)
	return g
}

func (g *cutRandom) entry(cookie uint64) Entry {
	e := g.m.entry(cookie>>7, cookie&127, 19+g.IntN(62))
	e.Type = []vfs.FileType{vfs.TypeReg, vfs.TypeDir, vfs.TypeLnk}[g.IntN(3)]
	return e
}

// batch draws changes for the directory. It can be empty.
func (g *cutRandom) batch(w *cutDir) []Change {
	there := map[uint64]Entry{}
	for _, e := range w.entries {
		there[e.Cookie] = e
	}
	zone := Whole()
	var keep *Range
	add, remove, replace := g.Float64(), g.Float64(), g.Float64()
	switch g.IntN(8) {
	case 0:
		add, remove = 0, 1
	case 1, 2:
		// Remove all but one block in a longer range around that block.
		add, remove = 0, 1
		if old := w.tree(); len(old) > 0 {
			r := old[g.IntN(len(old))].r
			keep = &r
			bits := r.Bits + uint8(g.IntN(57-int(r.Bits)))
			zone = Range{Start: r.Start >> bits << bits, Bits: bits}
		}
	case 3, 4:
		add, remove, replace = 0.1, 0.1, 0.1
	case 5:
		add, remove, replace = 0.7, 0, 0
	default:
		bits := uint8(g.IntN(57))
		hash := g.slots[g.IntN(len(g.slots))] >> 7
		zone = Range{Start: hash >> bits << bits, Bits: bits}
	}
	var changes []Change
	for _, cookie := range g.slots {
		if !cutHolds(zone, cookie>>7) || keep != nil && cutHolds(*keep, cookie>>7) {
			continue
		}
		old, is := there[cookie]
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
	return changes
}

// The seeds of TestSpliceRandom are 1 to cutRuns, with cutSteps batches for each.
// TestCheckAcceptsRandom runs the same ones.
const cutRuns, cutSteps = 160, 20

// TestSpliceRandom runs random batches one after the other, and judges each by the
// second builder and by the table of §11.
func TestSpliceRandom(t *testing.T) {
	rows := map[string]int{}
	depths := map[uint32]int{}
	forms := map[string]int{}
	done, deep := 0, 0
	for seed := uint64(1); seed <= cutRuns; seed++ {
		g := cutNewRandom(seed)
		w := cutNew(t, "", g.l, g.m.h, nil)
		w.rows = rows
		for i := range cutSteps {
			w.hint = fmt.Sprintf("seed %d, batch %d, node limit %d", seed, i, g.l.node)
			changes := g.batch(w)
			if len(changes) == 0 {
				continue
			}
			if cutTooDeep(cutApply(w.entries, changes), w.l) {
				if err := w.refused(changes); !errors.Is(err, ErrTooDeep) {
					t.Fatalf("%s: ADR 0066 §11: Splice = %v, want ErrTooDeep", w.hint, err)
				}
				deep++
				continue
			}
			w.splice(changes)
			done++
			depths[w.root.Depth]++
			switch {
			case w.root.Count == 0:
				forms["Empty"]++
			case w.root.Name == (seal.Name{}):
				forms["Inline"]++
			case w.root.Depth == 0:
				forms["Leaf"]++
			default:
				forms["Tree"]++
			}
		}
	}
	t.Logf("%d batches, and %d that need a fourth level; depths %v; forms %v; rows %v", done, deep, depths, forms, rows)
	for depth := range uint32(MaxDepth + 1) {
		if depths[depth] == 0 {
			t.Errorf("no random tree has the depth %d, so the test shows too little", depth)
		}
	}
	for _, form := range []string{"Empty", "Inline", "Leaf", "Tree"} {
		if forms[form] == 0 {
			t.Errorf("no random directory has the form %s, so the test shows too little", form)
		}
	}
	for row := range cutFetched {
		if rows[row] == 0 {
			t.Errorf("no random batch met the row %q, so the test shows too little", row)
		}
	}
}

// TestSpliceInvalid has one fault of step 1 in each case (§11). Nothing is fetched.
func TestSpliceInvalid(t *testing.T) {
	m := cutNewMaker()
	stored := m.pairs(4)
	good := m.entry(cutAt(8), 0, 30)
	next := m.entry(cutAt(9), 0, 30)
	with := func(change func(e *Entry)) Entry {
		e := good
		change(&e)
		m.h[e.Name] = cutAt(8)
		return e
	}
	low := with(func(e *Entry) { e.Name = "low" })
	low.Cookie = 5
	m.h["low"] = 0

	entries := []struct {
		name  string
		entry Entry
	}{
		{"a name of 0 bytes", with(func(e *Entry) { e.Name = "" })},
		{"a name of 256 bytes", with(func(e *Entry) { e.Name = strings.Repeat("x", 256) })},
		{"the name dot", with(func(e *Entry) { e.Name = "." })},
		{"the name dot dot", with(func(e *Entry) { e.Name = ".." })},
		{"the name slash", with(func(e *Entry) { e.Name = "/" })},
		{"a name with a slash", with(func(e *Entry) { e.Name = "a/b" })},
		{"a name with NUL", with(func(e *Entry) { e.Name = "a\x00b" })},
		{"number 0", with(func(e *Entry) { e.Number = 0 })},
		{"number 1", with(func(e *Entry) { e.Number = 1 })},
		{"number 2^39", with(func(e *Entry) { e.Number = 1 << 39 })},
		{"type 0", with(func(e *Entry) { e.Type = 0 })},
		{"type 3", with(func(e *Entry) { e.Type = 3 })},
		{"type 4", with(func(e *Entry) { e.Type = 4 })},
		{"type 6", with(func(e *Entry) { e.Type = 6 })},
		{"type 7", with(func(e *Entry) { e.Type = 7 })},
		{"type 257, whose low byte is 1", with(func(e *Entry) { e.Type = 257 })},
		{"cookie 5", low},
		// Its name has the hash that the cookie states, so bit 63 is the only fault.
		{"cookie with bit 63", m.entry(cutAt(8)|1<<56, 0, 30)},
		{"a cookie that is not the hash of the name", with(func(e *Entry) { e.Cookie += 128 })},
	}
	type bad struct {
		name    string
		changes []Change
	}
	cases := []bad{
		{"no changes, nil", nil},
		{"no changes, empty", []Change{}},
		{"two changes of one cookie", append(cutAdd(good), cutAdd(good)...)},
		{"changes that descend", append(cutAdd(next), cutAdd(good)...)},
		{"Old and New are both zero", []Change{{Cookie: good.Cookie}}},
		{"Old and New are equal", cutSwap(stored[0], stored[0])},
		{"New has another cookie than the change", []Change{{Cookie: good.Cookie, New: next}}},
		{"Old has another cookie than the change", []Change{{Cookie: stored[1].Cookie, Old: stored[0]}}},
		{"New has another c than the change", []Change{{Cookie: good.Cookie + 1, New: good}}},
	}
	for _, e := range entries {
		cases = append(cases,
			bad{"New: " + e.name, cutAdd(e.entry)},
			bad{"Old: " + e.name, cutGone(e.entry)},
			bad{"the last of two changes: " + e.name, cutBatch(cutGone(stored[0]), cutAdd(e.entry))})
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			w := cutNew(t, c.name, limits{leaf: 100, node: 4, group: 2}, m.h, stored)
			if err := w.refused(c.changes); !errors.Is(err, ErrInvalid) {
				t.Errorf("ADR 0066 §11: Splice = %v, want ErrInvalid", err)
			}
			if n := w.asked(); n != 0 {
				t.Errorf("ADR 0066 §11: there were %d fetches before the error, want none", n)
			}
		})
	}
	// The neighbour of all of them is sound.
	w := cutNew(t, "sound", limits{leaf: 100, node: 4, group: 2}, m.h, stored)
	w.splice(append(cutAdd(good), cutAdd(next)...))
}

// TestSpliceRootInvalid gives roots that break a rule of §9.
func TestSpliceRootInvalid(t *testing.T) {
	m := cutNewMaker()
	leaf := m.pairs(4)
	add := cutAdd(m.entry(cutAt(8), 0, 30))
	cases := []struct {
		name    string
		entries []Entry
		change  func(r *Root)
		rule    Rule
	}{
		{"depth 4", leaf, func(r *Root) { r.Depth = 4 }, RuleRootDepth},
		{"count 0", leaf, func(r *Root) { r.Count = 0 }, RuleRootSize},
		{"a leaf without a name", leaf, func(r *Root) { r.Name = seal.Name{} }, RuleRootShape},
		{"a byte after the inline entries", leaf[:1], func(r *Root) { r.Inline[InlineSize-1] = 1 }, RuleRootInline},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			w := cutNew(t, c.name, limits{leaf: 100, node: 4, group: 2}, m.h, c.entries)
			c.change(&w.root)
			rulesRefused(t, w.refused(add), c.rule)
			if n := w.asked(); n != 0 {
				t.Errorf("ADR 0066 §11: there were %d fetches before the error, want none", n)
			}
		})
	}
}

// TestSpliceConflict has changes that do not fit what is stored (§11, step 3), in
// each form that has entries.
func TestSpliceConflict(t *testing.T) {
	m := cutNewMaker()
	one := m.entry(cutAt(4), 0, 30)
	two := []Entry{m.entry(cutAt(12), 0, 35), m.entry(cutAt(12), 1, 35)}
	forms := []struct {
		name    string
		entries []Entry
	}{
		{"Inline", append([]Entry{one}, two[0])},
		{"Leaf", append([]Entry{one}, two...)},
		{"Tree", append(append(m.pairs(0, 2), one), two...)},
		{"Tree with an empty half", append(m.pairs(0, 2), one)},
	}
	same := m.entry(cutAt(4), 0, 30)
	longer := m.entry(cutAt(4), 0, 40)
	beside := m.entry(cutAt(4), 1, 30)
	near := m.entry(cutAt(5), 0, 30)
	far := m.entry(cutAt(9), 0, 30)
	farther := m.entry(cutAt(9), 1, 30)
	typed := one
	typed.Type = vfs.TypeDir
	moved := one
	moved.Cookie++

	cases := []struct {
		name    string
		changes []Change
		fits    bool
	}{
		{"Old has another number", cutGone(cutNumber(one)), false},
		{"Old has another type", cutGone(typed), false},
		{"Old has another name", cutGone(same), false},
		{"Old has a longer name", cutGone(longer), false},
		{"Old has another number, and New is right", cutSwap(cutNumber(one), one), false},
		{"Old is where nothing is, with the same hash", cutGone(beside), false},
		{"Old is where nothing is, near an entry", cutGone(near), false},
		{"Old is where nothing is, in the other half", cutGone(far), false},
		{"Old is absent where an entry is", cutAdd(same), false},
		{"Old is absent where the same entry is", cutAdd(one), false},
		{"a second name that is stored", cutAdd(moved), false},
		{"one new name twice in a batch", append(cutAdd(far), cutAdd(cutName(farther, far))...), false},
		{"a fault in the last change only", append(cutSwap(one, cutNumber(one)), cutGone(far)...), false},

		{"the name moves to a higher c", append(cutGone(one), cutAdd(moved)...), true},
		{"the name moves, and another takes its cookie", append(cutSwap(one, same), cutAdd(moved)...), true},
	}
	for _, form := range forms {
		for _, c := range cases {
			name := form.name + ", " + c.name
			t.Run(name, func(t *testing.T) {
				w := cutNew(t, name, limits{leaf: 100, node: 4, group: 2}, m.h, form.entries)
				if c.fits {
					w.splice(c.changes)
					return
				}
				if err := w.refused(c.changes); !errors.Is(err, ErrConflict) {
					t.Errorf("ADR 0066 §11: Splice = %v, want ErrConflict", err)
				}
			})
		}
	}
}

// TestSpliceConflictInGroup has two names, or two places of one name, with one hash.
// Three cases store two entries with this hash, and the two with a lower c store one.
func TestSpliceConflictInGroup(t *testing.T) {
	m := cutNewMaker()
	a, b := m.entry(cutAt(4), 0, 30), m.entry(cutAt(4), 1, 30)
	low := b
	low.Cookie--
	cases := []struct {
		name    string
		entries []Entry
		changes []Change
		fits    bool
	}{
		{"a replacement takes the other name", []Entry{a, b}, cutSwap(b, cutName(b, a)), false},
		{"the lower one takes the other name", []Entry{a, b}, cutSwap(a, cutName(a, b)), false},
		{"the two names change places", []Entry{a, b}, append(cutSwap(a, cutName(a, b)), cutSwap(b, cutName(b, a))...), true},
		{"the name moves to a lower c", []Entry{b}, append(cutAdd(low), cutGone(b)...), true},
		{"the name comes at a lower c, and stays", []Entry{b}, cutAdd(low), false},
	}
	for _, c := range cases {
		for _, form := range []string{"Inline", "Tree"} {
			name := form + ", " + c.name
			t.Run(name, func(t *testing.T) {
				entries := c.entries
				if form == "Tree" {
					entries = append(m.pairs(0, 8, 12), entries...)
				}
				w := cutNew(t, name, limits{leaf: 100, node: 4, group: 2}, m.h, entries)
				if c.fits {
					w.splice(c.changes)
					return
				}
				if err := w.refused(c.changes); !errors.Is(err, ErrConflict) {
					t.Errorf("ADR 0066 §11: Splice = %v, want ErrConflict", err)
				}
			})
		}
	}
}

// TestSpliceConflictApart has equal names whose entries are not neighbours: another
// name with the same hash is between them.
func TestSpliceConflictApart(t *testing.T) {
	m := cutNewMaker()
	hash := cutAt(4)
	a, b, c := m.entry(hash, 0, 30), m.entry(hash, 1, 30), m.entry(hash, 2, 30)
	again := cutName(c, a)
	var others []Entry
	for _, p := range []uint64{0, 8, 12} {
		others = append(others, m.entry(cutAt(p), 0, 33), m.entry(cutAt(p), 1, 33), m.entry(cutAt(p), 2, 33))
	}
	cases := []struct {
		name    string
		entries []Entry
		changes []Change
		fits    bool
	}{
		{"the first name comes again as the third", []Entry{a, b}, cutAdd(again), false},
		{"the third takes the first name", []Entry{a, b, c}, cutSwap(c, again), false},
		{"one name comes on both sides of another", []Entry{b}, cutAdd(a, again), false},
		{"a third name comes", []Entry{a, b}, cutAdd(c), true},
		{"the first name moves past the second", []Entry{a, b}, cutBatch(cutGone(a), cutAdd(again)), true},
	}
	for _, c := range cases {
		for _, form := range []string{"Inline", "Tree"} {
			name := form + ", " + c.name
			t.Run(name, func(t *testing.T) {
				entries := slices.Clone(c.entries)
				if form == "Tree" {
					entries = append(entries, others...)
				}
				w := cutNew(t, name, limits{leaf: 100, node: 4, group: 3}, m.h, entries)
				if c.fits {
					w.splice(c.changes)
					return
				}
				if err := w.refused(c.changes); !errors.Is(err, ErrConflict) {
					t.Errorf("ADR 0066 §11: Splice = %v, want ErrConflict", err)
				}
			})
		}
	}
}

// ways is the blocks on the way to the changes, which step 2 of §11 fetches.
func (w *cutDir) ways(changes []Change) []fakeBlock {
	w.t.Helper()
	return slices.DeleteFunc(w.tree(), func(b fakeBlock) bool {
		return !slices.ContainsFunc(changes, func(c Change) bool { return cutHolds(b.r, c.Cookie>>7) })
	})
}

// TestSpliceConflictBeforeJoin has a wrong Old and a removal that would join a block.
// ErrConflict comes before any fetch of step 4 (§11, step 3).
func TestSpliceConflictBeforeJoin(t *testing.T) {
	for _, side := range cutSides() {
		t.Run(side.name, func(t *testing.T) {
			m := cutNewMaker()
			entries, _, bad := side.make(m)
			w := cutNew(t, side.name, limits{leaf: 100, node: side.node, group: 2}, m.h, entries)
			b := w.at(side.level, cutPart(2, 1))
			join := bad["a removal after which P fits"]
			wrong := cutNumber(w.entries[len(w.entries)-1])
			changes := cutBatch(join, cutGone(wrong))
			if err := w.refused(changes); !errors.Is(err, ErrConflict) {
				t.Errorf("ADR 0066 §11: Splice = %v, want ErrConflict", err)
			}
			cutTimes(t, w, "the block to join", b, 0)
			w.judgeAsked(w.ways(changes)...)
			// The removal alone does need the block.
			w.splice(join)
			cutTimes(t, w, "the block to join", b, 1)
		})
	}
}

// TestSpliceTooDeep needs a fourth level with a node limit of 2. The changes that do
// not grow then succeed (§8).
func TestSpliceTooDeep(t *testing.T) {
	m := cutNewMaker()
	l := limits{leaf: 100, node: 2, group: 2}
	full := m.pairs(0, 2, 4, 6, 8, 10, 12, 14)
	more := m.entry(cutAt(1), 0, 20)

	w := cutNew(t, "one name more", l, m.h, full)
	if w.root.Depth != 3 {
		t.Fatalf("the case has the depth %d, want 3", w.root.Depth)
	}
	changes := cutBatch(cutAdd(more), cutSwap(full[8], cutNumber(full[8])), cutGone(full[15]))
	if err := w.refused(changes); !errors.Is(err, ErrTooDeep) {
		t.Errorf("ADR 0066 §11: Splice = %v, want ErrTooDeep", err)
	}
	w.splice(cutWithout(changes, Change.Grows))

	w = cutNew(t, "all names at once", l, m.h, nil)
	if err := w.refused(cutBatch(cutAdd(full...), cutAdd(more))); !errors.Is(err, ErrTooDeep) {
		t.Errorf("ADR 0066 §11: Splice = %v, want ErrTooDeep", err)
	}
	w.splice(cutAdd(full...))
}

// TestSpliceFull has a directory whose top node states nearly 2^32 entries. The
// block that would hold most of them does not exist, and nothing may ask for it.
func TestSpliceFull(t *testing.T) {
	m := cutNewMaker()
	l := limits{leaf: 100, node: 2, group: 2}
	leaves := [][]Entry{
		{m.entry(cutAt(0), 0, 30), m.entry(cutAt(1), 0, 30)},
		{m.entry(cutAt(4), 0, 30), m.entry(cutAt(5), 0, 30)},
	}
	add := cutAdd(m.entry(cutAt(2), 0, 20))
	gone := cutGone(leaves[0][0])

	cases := []struct {
		name    string
		count   uint32
		changes []Change
		want    uint32 // 0 for ErrFull
	}{
		{"one name more than the most", MaxEntries, add, 0},
		{"the last name that fits", MaxEntries - 1, add, MaxEntries},
		{"one name for another", MaxEntries, cutBatch(gone, add), MaxEntries},
		{"one name less", MaxEntries, gone, MaxEntries - 1},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := newFakeBlocks()
			store := func(kind seal.Kind, p []byte, err error) seal.Name {
				t.Helper()
				if err != nil {
					t.Fatalf("a block of the case: %v", err)
				}
				ref, err := f.Name(kind, p)
				if err != nil {
					t.Fatalf("a block of the case has no name: %v", err)
				}
				f.store([]tree.Block{{Ref: ref, Plaintext: p}})
				return ref.Name
			}
			var children []Child
			for i, entries := range leaves {
				r := cutPart(2, uint64(i))
				p, err := encodeLeaf(r, entries, l)
				children = append(children, Child{Name: store(seal.KindDirent, p, err), Range: r, Sum: Sum{Bytes: 60, Count: 2}})
			}
			p, err := encodeNode(1, cutPart(1, 0), false, children, l)
			low := Child{Name: store(seal.KindIndirect, p, err), Range: cutPart(1, 0), Sum: Sum{Nodes: 2, Bytes: 120, Count: 4}}
			high := rulesC(0x77, rulesHalf, 55, 2, 20*uint64(c.count-4), c.count-4)
			p, err = encodeNode(2, Whole(), true, []Child{low, high}, l)
			old := Root{Size: 120 + high.Sum.Bytes, Count: c.count, Depth: 2, Name: store(seal.KindIndirect, p, err)}

			d, err := newDirs(f, m.h, l)
			if err != nil {
				t.Fatalf("newDirs = %v, want no error", err)
			}
			root, list, err := d.Splice(context.Background(), old, c.changes)
			if f.fetched()[cutRef(1, high.Name)] != 0 {
				t.Error("ADR 0066 §11: Splice asked for the node that no change needs")
			}
			if c.want == 0 {
				if !errors.Is(err, ErrFull) {
					t.Errorf("ADR 0066 §11: Splice = %v, want ErrFull", err)
				}
				if root != (Root{}) || len(list) != 0 {
					t.Errorf("ADR 0066 §11: after ErrFull there are %d blocks and the root %s", len(list), cutShow(root))
				}
				return
			}
			if err != nil {
				t.Fatalf("ADR 0066 §2: Splice = %v, want no error", err)
			}
			size := old.Size
			for _, change := range c.changes {
				size += uint64(change.New.Size())
				size -= uint64(change.Old.Size())
			}
			if root.Count != c.want || root.Size != size || root.Depth != 2 {
				t.Errorf("ADR 0066 §2: the root is %s, want count %d, size %d and depth 2", cutShow(root), c.want, size)
			}
			if len(list) != 3 {
				t.Errorf("ADR 0066 §11: the list has %d blocks, want a leaf and two nodes", len(list))
			}
		})
	}
}

// cutStore puts an encoded block of a case into f. err is that of its encoder.
func cutStore(t *testing.T, f *fakeBlocks, kind seal.Kind, p []byte, err error) block.Ref {
	t.Helper()
	if err != nil {
		t.Fatalf("a block of the case: %v", err)
	}
	ref, err := f.Name(kind, p)
	if err != nil {
		t.Fatalf("a block of the case has no name: %v", err)
	}
	f.store([]tree.Block{{Ref: ref, Plaintext: p}})
	return ref
}

// TestSpliceFullBeforeJoin has a batch that joins two leaves and adds one name more
// than it removes. ErrFull comes before any fetch of step 4 (§11, step 3).
func TestSpliceFullBeforeJoin(t *testing.T) {
	m := cutNewMaker()
	l := limits{leaf: 100, node: 2, group: 2}
	// A has 70 bytes and B 40. After the changes both have 100 together.
	a := []Entry{m.entry(cutAt(0), 0, 50), m.entry(cutAt(1), 0, 20)}
	b := []Entry{m.entry(cutAt(4), 0, 20), m.entry(cutAt(5), 0, 20)}
	changes := cutBatch(cutGone(a[0]), cutAdd(m.entry(cutAt(2), 0, 20), m.entry(cutAt(3), 0, 20)))

	cases := []struct {
		name  string
		count uint32
		full  bool
	}{
		{"one name more than the most", MaxEntries, true},
		{"the last name that fits", MaxEntries - 1, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := newFakeBlocks()
			p, err := encodeLeaf(cutPart(2, 0), a, l)
			refA := cutStore(t, f, seal.KindDirent, p, err)
			p, err = encodeLeaf(cutPart(2, 1), b, l)
			refB := cutStore(t, f, seal.KindDirent, p, err)
			leaves := []Child{
				{Name: refA.Name, Range: cutPart(2, 0), Sum: Sum{Bytes: 70, Count: 2}},
				{Name: refB.Name, Range: cutPart(2, 1), Sum: Sum{Bytes: 40, Count: 2}},
			}
			p, err = encodeNode(1, cutPart(1, 0), false, leaves, l)
			refLow := cutStore(t, f, seal.KindIndirect, p, err)
			// The other half has nearly all entries, and does not exist.
			high := rulesC(0x77, rulesHalf, 55, 2, 20*uint64(c.count-4), c.count-4)
			halves := []Child{
				{Name: refLow.Name, Range: cutPart(1, 0), Sum: Sum{Nodes: 2, Bytes: 110, Count: 4}},
				high,
			}
			p, err = encodeNode(2, Whole(), true, halves, l)
			top := cutStore(t, f, seal.KindIndirect, p, err)
			old := Root{Size: 110 + high.Sum.Bytes, Count: c.count, Depth: 2, Name: top.Name}

			d, err := newDirs(f, m.h, l)
			if err != nil {
				t.Fatalf("newDirs = %v, want no error", err)
			}
			root, list, err := d.Splice(context.Background(), old, changes)
			times := f.fetched()[refB]
			if !c.full {
				if err != nil {
					t.Fatalf("ADR 0066 §2: Splice = %v, want no error", err)
				}
				if root.Count != MaxEntries || times != 1 {
					t.Errorf("ADR 0066 §11: count %d, and B was fetched %d times, want %d and once", root.Count, times, uint32(MaxEntries))
				}
				return
			}
			if !errors.Is(err, ErrFull) {
				t.Errorf("ADR 0066 §11: Splice = %v, want ErrFull", err)
			}
			if times != 0 {
				t.Errorf("ADR 0066 §11: the block to join was fetched %d times before ErrFull, want never", times)
			}
			if root != (Root{}) || len(list) != 0 {
				t.Errorf("ADR 0066 §11: after ErrFull there are %d blocks and the root %s", len(list), cutShow(root))
			}
		})
	}
}

// cutGate is a tree.Blocks whose Fetch and Name can fail, wait or panic. The real
// Fetch behind it never sees the ctx, so only the test decides what a ctx does.
type cutGate struct {
	*fakeBlocks
	fetch  func(ctx context.Context, r block.Ref) error
	name   func(k seal.Kind) error
	active atomic.Int32
}

func (g *cutGate) Fetch(ctx context.Context, r block.Ref) ([]byte, error) {
	g.active.Add(1)
	defer g.active.Add(-1)
	if g.fetch != nil {
		if err := g.fetch(ctx, r); err != nil {
			return nil, err
		}
	}
	return g.fakeBlocks.Fetch(context.Background(), r)
}

func (g *cutGate) Name(k seal.Kind, plaintext []byte) (block.Ref, error) {
	if g.name != nil {
		if err := g.name(k); err != nil {
			return block.Ref{}, err
		}
	}
	return g.fakeBlocks.Name(k, plaintext)
}

// gate puts a cutGate between the directory and its blocks.
func (w *cutDir) gate(h Hasher) *cutGate {
	w.t.Helper()
	g := &cutGate{fakeBlocks: w.f}
	d, err := newDirs(g, h, w.l)
	if err != nil {
		w.t.Fatalf("%s: newDirs = %v, want no error", w.hint, err)
	}
	w.d = d
	return g
}

// cutBarrier holds callers until a number of them has come.
type cutBarrier struct {
	want int32
	came atomic.Int32
	once sync.Once
	open chan struct{}
	late atomic.Bool // the number did not come in time
}

func cutNewBarrier(want int32) *cutBarrier {
	return &cutBarrier{want: want, open: make(chan struct{})}
}

// arrive returns the place of the caller, from 1.
func (b *cutBarrier) arrive() int32 {
	n := b.came.Add(1)
	if n == b.want {
		// Give a worker too many the chance to come too.
		for range 1000 {
			runtime.Gosched()
		}
		b.once.Do(func() { close(b.open) })
	}
	select {
	case <-b.open:
	case <-time.After(cutPatience):
		b.late.Store(true)
		b.once.Do(func() { close(b.open) })
	}
	return n
}

// cutNoneLeft holds that no goroutine of a call is left. One ends a little after its
// last step, so it asks again for a while, as ADR 0064 §13 allows.
func cutNoneLeft(t *testing.T, before int) {
	t.Helper()
	end := time.Now().Add(5 * time.Second)
	for runtime.NumGoroutine() > before {
		if time.Now().After(end) {
			t.Errorf("ADR 0066 §11: %d goroutines are left, and there were %d before the call", runtime.NumGoroutine(), before)
			return
		}
		runtime.Gosched()
	}
}

// cutWide is a top node above 16 leaves, and a batch with one change in each leaf.
func cutWide(t *testing.T, hint string) (*cutDir, *cutMaker, []Change) {
	t.Helper()
	m := cutNewMaker()
	var entries []Entry
	var changes []Change
	for p := range uint64(16) {
		pair := m.pair(cutAt(p))
		entries = append(entries, pair...)
		changes = append(changes, cutSwap(pair[0], cutNumber(pair[0]))...)
	}
	w := cutNew(t, hint, limits{leaf: 100, node: 16, group: 2}, m.h, entries)
	if n := len(w.tree()); n != 17 {
		t.Fatalf("the case has %d blocks, want 17", n)
	}
	return w, m, changes
}

// TestSpliceEightFetches holds the first 8 leaves until all 8 are asked for.
func TestSpliceEightFetches(t *testing.T) {
	w, _, changes := cutWide(t, "16 leaves on the way")
	barrier := cutNewBarrier(8)
	w.f.onFetch(func(_ context.Context, r block.Ref) {
		if r.Kind == seal.KindDirent {
			barrier.arrive()
		}
	})
	w.splice(changes)
	if barrier.late.Load() {
		t.Error("ADR 0066 §11: 8 fetches at once were never reached")
	}
	if n := w.f.most(); n != 8 {
		t.Errorf("ADR 0066 §11: %d fetches at one time, want 8", n)
	}
}

// TestSpliceEightJoins has 16 leaves on the way, and 16 that are joined with them.
func TestSpliceEightJoins(t *testing.T) {
	m := cutNewMaker()
	var entries []Entry
	var changes []Change
	for p := range uint64(16) {
		low, high := cutAt(p), cutAt(p)|1<<51
		gone := m.entry(low, 0, 35)
		entries = append(entries, gone, m.entry(low, 1, 30), m.entry(high, 0, 35), m.entry(high, 1, 30))
		changes = append(changes, cutGone(gone)...)
	}
	w := cutNew(t, "16 joins", limits{leaf: 100, node: 32, group: 2}, m.h, entries)
	w.splice(changes)
	if n := w.rows[cutLeafJoined]; n != 16 {
		t.Fatalf("the case joins %d leaves, want 16", n)
	}
	if n := w.f.most(); n > 8 {
		t.Errorf("ADR 0066 §11: %d fetches at one time, want at most 8", n)
	}
}

// TestSpliceRounds has needs of two levels (§11). In the lower half, a node with one
// child must be joined, and only its bytes show the leaf X that must be joined too. In
// the upper half, the leaf Y must be joined, which is known from the start. So the node
// comes first and alone, and then X and Y come in one round.
//
// X and Y wait for each other in Fetch. If Y were in the round of the node, or in one
// before it, X could not come while Y waits.
func TestSpliceRounds(t *testing.T) {
	m := cutNewMaker()
	first := m.pair(cutAt(0))
	more := m.pairs(1, 2)
	gone := m.entry(cutAt(8), 0, 45)
	entries := slices.Concat(first, more, m.pairs(12, 13, 14), []Entry{
		m.entry(cutAt(4), 0, 30), // X
		gone, m.entry(cutAt(9), 0, 20),
		m.entry(cutAt(10), 0, 30), m.entry(cutAt(11), 0, 30), // Y
	})
	w := cutNew(t, "needs of two levels", limits{leaf: 100, node: 3, group: 2}, m.h, entries)
	node := w.at(1, cutPart(2, 1))
	x, y := w.at(0, cutPart(2, 1)), w.at(0, cutPart(3, 5))
	if len(node.children) != 1 {
		t.Fatalf("the case has a node with %d children, want 1", len(node.children))
	}
	changes := cutBatch(cutGone(first[1], gone), cutGone(more...))
	ways := len(w.ways(changes))

	var mu sync.Mutex
	var order []block.Ref
	barrier := cutNewBarrier(2)
	w.f.onFetch(func(_ context.Context, r block.Ref) {
		mu.Lock()
		order = append(order, r)
		mu.Unlock()
		if r == x.ref || r == y.ref {
			barrier.arrive()
		}
	})
	w.splice(changes)

	if barrier.late.Load() {
		t.Error("ADR 0066 §11: the leaf that was known from the start and the one that the node shows did not come in one round")
	}
	if len(order) != ways+3 {
		t.Fatalf("ADR 0066 §11: there were %d fetches, want %d on the ways and 3 for the joins", len(order), ways)
	}
	if order[ways] != node.ref {
		t.Errorf("ADR 0066 §11: the first fetch after the ways is %v, want the node %v", order[ways], node.ref)
	}
}

// TestSpliceContext covers a ctx that ends (ADR 0064 §12): Splice looks at it only
// through Fetch, and returns what Fetch returns.
func TestSpliceContext(t *testing.T) {
	ended, end := context.WithCancel(context.Background())
	end()
	honour := func(ctx context.Context, _ block.Ref) error { return ctx.Err() }

	t.Run("ended before the call", func(t *testing.T) {
		w, m, changes := cutWide(t, "ended before")
		w.gate(m.h).fetch = honour
		w.ctx = ended
		if err := w.refused(changes); err != context.Canceled {
			t.Errorf("ADR 0064 §12: Splice = %v, want the bare context.Canceled", err)
		}
	})
	t.Run("ended before the call, and each Fetch succeeds", func(t *testing.T) {
		w, m, changes := cutWide(t, "ended, all fetched")
		w.gate(m.h)
		w.ctx = ended
		w.splice(changes)
	})
	t.Run("ended before a call that needs no block", func(t *testing.T) {
		m := cutNewMaker()
		w := cutNew(t, "ended, inline", limits{leaf: 100, node: 4, group: 2}, m.h, []Entry{m.entry(cutAt(1), 0, 30)})
		w.gate(m.h).fetch = honour
		w.ctx = ended
		w.splice(cutAdd(m.entry(cutAt(2), 0, 30)))
	})
	t.Run("ends during the fetches", func(t *testing.T) {
		w, m, changes := cutWide(t, "ends during")
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		w.ctx = ctx
		g := w.gate(m.h)
		barrier := cutNewBarrier(8)
		var unseen atomic.Bool
		g.fetch = func(ctx context.Context, r block.Ref) error {
			if r.Kind != seal.KindDirent {
				return nil
			}
			if barrier.arrive() == 1 {
				cancel()
			}
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(cutPatience):
				unseen.Store(true)
				return nil
			}
		}
		before := runtime.NumGoroutine()
		if err := w.refused(changes); err != context.Canceled {
			t.Errorf("ADR 0064 §12: Splice = %v, want the bare context.Canceled", err)
		}
		if n := g.active.Load(); n != 0 {
			t.Errorf("ADR 0066 §11: Splice returned while %d fetches ran", n)
		}
		if unseen.Load() {
			t.Error("ADR 0064 §12: the end of the caller's ctx did not reach a Fetch")
		}
		cutNoneLeft(t, before)
	})
}

// TestSpliceFirstFailure has 8 fetches at once. One fails, and the others end only
// when their ctx does. So the first failure must end them, and must be the error.
func TestSpliceFirstFailure(t *testing.T) {
	w, m, changes := cutWide(t, "the first failure")
	g := w.gate(m.h)
	down := errors.New("the store is down")
	barrier := cutNewBarrier(8)
	var unseen atomic.Bool
	g.fetch = func(ctx context.Context, r block.Ref) error {
		if r.Kind != seal.KindDirent {
			return nil
		}
		if barrier.arrive() == 1 {
			return down
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(cutPatience):
			unseen.Store(true)
			return nil
		}
	}
	before := runtime.NumGoroutine()
	if err := w.refused(changes); err != down {
		t.Errorf("ADR 0064 §12: Splice = %v, want the first failure itself", err)
	}
	if n := g.active.Load(); n != 0 {
		t.Errorf("ADR 0066 §11: Splice returned while %d fetches ran", n)
	}
	if barrier.late.Load() || unseen.Load() {
		t.Error("ADR 0064 §12: the first failure did not end the other fetches")
	}
	if n := barrier.came.Load(); n != 8 {
		t.Errorf("ADR 0064 §12: %d leaves were asked for, want none after the failure of the first 8", n)
	}
	cutNoneLeft(t, before)
}

// cutPanic is the value with which do panics, or nil.
func cutPanic(do func()) (value any) {
	defer func() {
		value = recover()
	}()
	do()
	return nil
}

// TestSplicePanic has a Fetch that panics (ADR 0064 §12). Any of the leaves can be
// fetched by the caller's goroutine or by another one, so each is tried.
func TestSplicePanic(t *testing.T) {
	type mark struct{ block int }
	w, m, changes := cutWide(t, "a panic")
	g := w.gate(m.h)
	run := func(name string, value *mark, fetch func(r block.Ref)) {
		t.Helper()
		g.fetch = func(_ context.Context, r block.Ref) error {
			fetch(r)
			return nil
		}
		before := runtime.NumGoroutine()
		got := cutPanic(func() {
			_, _, err := w.d.Splice(context.Background(), w.root, changes)
			t.Errorf("%s: ADR 0064 §12: Splice returned %v, want a panic", name, err)
		})
		if got != any(value) {
			t.Errorf("%s: ADR 0064 §12: the caller got the panic %v, want the value of Fetch", name, got)
		}
		if n := g.active.Load(); n != 0 {
			t.Errorf("%s: ADR 0066 §11: the panic came while %d fetches ran", name, n)
		}
		cutNoneLeft(t, before)
	}
	for i, b := range w.tree() {
		value := &mark{i}
		run(fmt.Sprintf("block %d", i), value, func(r block.Ref) {
			if r == b.ref {
				panic(value)
			}
		})
	}

	// 8 at once, so the caller's goroutine and started ones.
	value := &mark{-1}
	barrier := cutNewBarrier(8)
	run("8 leaves at once", value, func(r block.Ref) {
		if r.Kind == seal.KindDirent {
			barrier.arrive()
			panic(value)
		}
	})
	if barrier.late.Load() {
		t.Error("ADR 0066 §11: 8 fetches at once were never reached")
	}
}

// TestSpliceNameFails has a Name that fails, for a leaf and for a node.
func TestSpliceNameFails(t *testing.T) {
	for _, kind := range []seal.Kind{seal.KindDirent, seal.KindIndirect} {
		t.Run(kind.String(), func(t *testing.T) {
			w, m, changes := cutWide(t, kind.String())
			g := w.gate(m.h)
			refused := errors.New("no name")
			g.name = func(k seal.Kind) error {
				if k == kind {
					return refused
				}
				return nil
			}
			if err := w.refused(changes); err != refused {
				t.Errorf("ADR 0066 §11: Splice = %v, want the error of Name itself", err)
			}
			g.name = nil
			w.splice(changes)
		})
	}
}
