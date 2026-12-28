package change

// The changed names of one directory in one set (ADR 0068 §8 and §13), against a model
// that is a plain map. A Splits is what Missing of internal/dir gives (§13).

import (
	"math"
	"math/bits"
	"math/rand/v2"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"strata/internal/dir"
	"strata/internal/vfs"
)

// namesWays is the number of ranges around one hash, from 1 hash to all of them.
const namesWays = 57

// namesStored is the stored directory of a model. Whether a range of it is split is a
// fixed random bit for each range and level.
type namesStored struct {
	seed    uint64
	cookies []uint64 // every cookie that the test uses, ascending
	entries map[uint64]dir.Entry
}

type namesSplit struct {
	r     dir.Range
	level int
}

func (s *namesStored) split(k namesSplit) bool {
	h := s.seed + (k.r.Start+1)*0x9e3779b97f4a7c15 + uint64(k.r.Bits)*0xbf58476d1ce4e5b9 + uint64(k.level)*0x94d049bb133111eb
	h = (h ^ h>>30) * 0xbf58476d1ce4e5b9
	h = (h ^ h>>27) * 0x94d049bb133111eb
	return h>>63 == 1
}

// within gives the cookies of the test that are in r.
func (s *namesStored) within(r dir.Range) []uint64 {
	first, _ := slices.BinarySearch(s.cookies, r.Start<<7)
	end, _ := slices.BinarySearch(s.cookies, (r.Start+1<<r.Bits)<<7)
	return s.cookies[first:end]
}

// namesModel is one set over what is below it: a sealed set, or the stored directory.
type namesModel struct {
	stored *namesStored
	below  *namesModel
	kept   map[uint64]dir.Entry // only what differs from below
	splits map[namesSplit]bool  // only what differs from below
}

func newNamesModel(stored *namesStored, below *namesModel) *namesModel {
	return &namesModel{stored, below, map[uint64]dir.Entry{}, map[namesSplit]bool{}}
}

// entry is what the directory has with this set and all below it.
func (m *namesModel) entry(cookie uint64) dir.Entry {
	for l := m; l != nil; l = l.below {
		if e, ok := l.kept[cookie]; ok {
			return e
		}
	}
	return m.stored.entries[cookie]
}

// old is what the directory has without this set.
func (m *namesModel) old(cookie uint64) dir.Entry {
	if m.below == nil {
		return m.stored.entries[cookie]
	}
	return m.below.entry(cookie)
}

func (m *namesModel) split(k namesSplit) bool {
	for l := m; l != nil; l = l.below {
		if s, ok := l.splits[k]; ok {
			return s
		}
	}
	return m.stored.split(k)
}

func (m *namesModel) oldSplit(k namesSplit) bool {
	if m.below == nil {
		return m.stored.split(k)
	}
	return m.below.split(k)
}

// change is what the set must keep for a cookie, if it keeps it.
func (m *namesModel) change(cookie uint64) (dir.Change, bool) {
	e, ok := m.kept[cookie]
	return dir.Change{Cookie: cookie, Old: m.old(cookie), New: e}, ok
}

// keeps gives the kept cookies, ascending.
func (m *namesModel) keeps() []uint64 {
	var s []uint64
	for _, c := range m.stored.cookies {
		if _, ok := m.kept[c]; ok {
			s = append(s, c)
		}
	}
	return s
}

// equal says that the directory holds in r the same as old does.
func (m *namesModel) equal(r dir.Range, old func(uint64) dir.Entry) bool {
	for _, c := range m.stored.within(r) {
		if m.entry(c) != old(c) {
			return false
		}
	}
	return true
}

// namesAround is the range of 2^b hashes around a cookie.
func namesAround(cookie uint64, b int) dir.Range {
	return dir.Range{Start: cookie >> 7 >> b << b, Bits: uint8(b)}
}

// step changes the model so that each cookie of next has its entry there, and returns the
// step with the Splits that Missing gives for it. A range whose entries are the same as
// below has the split of below. Each other one around a changed cookie can get any.
func (m *namesModel) step(rng *rand.Rand, next map[uint64]dir.Entry) ([]dir.Change, []dir.Splits) {
	var step []dir.Change
	for _, c := range m.stored.cookies {
		if e, ok := next[c]; ok && e != m.entry(c) {
			step = append(step, dir.Change{Cookie: c, Old: m.entry(c), New: e})
		}
	}
	for _, ch := range step {
		if ch.New == m.old(ch.Cookie) {
			delete(m.kept, ch.Cookie)
		} else {
			m.kept[ch.Cookie] = ch.New
		}
	}
	splits := make([]dir.Splits, len(step))
	done := map[dir.Range]bool{}
	for i, ch := range step {
		for b := range namesWays {
			r := namesAround(ch.Cookie, b)
			if done[r] {
				continue // it is only in the Splits of the first change in it
			}
			done[r] = true
			asBelow := m.equal(r, m.old)
			asStored := m.equal(r, func(c uint64) dir.Entry { return m.stored.entries[c] })
			for level := range dir.MaxDepth {
				k := namesSplit{r, level}
				was := m.split(k)
				now := was
				switch {
				case asBelow:
					now = m.oldSplit(k)
				case asStored:
					now = m.stored.split(k)
				case rng.IntN(6) == 0:
					now = !was
				}
				switch {
				case now && !was:
					splits[i].Made[level] |= 1 << b
				case was && !now:
					splits[i].Undone[level] |= 1 << b
				}
				if now == m.oldSplit(k) {
					delete(m.splits, k)
				} else {
					m.splits[k] = now
				}
			}
		}
	}
	return step, splits
}

// random picks 1 to 4 cookies and what they are to have: nothing, what the stored
// directory or the set below has, or something new.
func (m *namesModel) random(rng *rand.Rand) map[uint64]dir.Entry {
	next := map[uint64]dir.Entry{}
	for range 1 + rng.IntN(4) {
		c := m.stored.cookies[rng.IntN(len(m.stored.cookies))]
		switch rng.IntN(5) {
		case 0:
			next[c] = dir.Entry{}
		case 1:
			next[c] = m.stored.entries[c]
		case 2:
			next[c] = m.old(c)
		default:
			next[c] = namesEntry(rng, c)
		}
	}
	return next
}

// both makes one step in the model and in the set. Without a change there is no step.
func (m *namesModel) both(rng *rand.Rand, set *names, next map[uint64]dir.Entry) {
	if step, splits := m.step(rng, next); len(step) > 0 {
		set.apply(step, splits)
	}
}

// merged is the model of the set after putUnder with the one below it.
func (m *namesModel) merged() *namesModel {
	u := newNamesModel(m.stored, m.below.below)
	for _, c := range m.stored.cookies {
		if e := m.entry(c); e != u.old(c) {
			u.kept[c] = e
		}
	}
	for _, l := range []*namesModel{m.below, m} {
		for k := range l.splits {
			if s := m.split(k); s != u.oldSplit(k) {
				u.splits[k] = s
			}
		}
	}
	return u
}

// sums gives those of all ranges around a cookie, by Bits.
func (m *namesModel) sums(cookie uint64) [namesWays]dir.Sums {
	var at [namesWays]dir.Sums
	hash := cookie >> 7
	for c, e := range m.kept {
		b := bits.Len64(hash ^ c>>7) // of the smallest range with both hashes
		old := m.old(c)
		at[b].Bytes += int64(e.Size()) - int64(old.Size())
		if e != (dir.Entry{}) {
			at[b].Count++
		}
		if old != (dir.Entry{}) {
			at[b].Count--
		}
	}
	for k, split := range m.splits {
		b := max(int(k.r.Bits), bits.Len64(hash^k.r.Start))
		if split {
			at[b].Splits[k.level]++
		} else {
			at[b].Splits[k.level]--
		}
	}
	for b := 1; b < namesWays; b++ {
		at[b] = namesAdd(at[b], at[b-1])
	}
	return at
}

func namesAdd(a, b dir.Sums) dir.Sums {
	a.Bytes += b.Bytes
	a.Count += b.Count
	for l := range a.Splits {
		a.Splits[l] += b.Splits[l]
	}
	return a
}

func (m *namesModel) charge() int64 {
	var sum, splits int64
	for c, e := range m.kept {
		sum += int64(1024 + len(m.old(c).Name) + len(e.Name) + e.Size())
	}
	for _, split := range m.splits {
		if split {
			splits++
		} else {
			splits--
		}
	}
	return sum + 3072*max(splits, 0)
}

func namesEntry(rng *rand.Rand, cookie uint64) dir.Entry {
	return dir.Entry{
		Cookie: cookie,
		Number: 2 + rng.Uint64N(1<<30),
		Type:   vfs.TypeReg,
		Name:   strings.Repeat("n", 1+rng.IntN(255)),
	}
}

// namesCheck compares everything that a set says with the model.
func namesCheck(t *testing.T, rng *rand.Rand, got *names, m *namesModel) {
	t.Helper()
	if n := got.len(); n != len(m.kept) {
		t.Fatalf("len() = %d, want %d: a set keeps the net of each name (ADR 0068 §13)", n, len(m.kept))
	}
	if c := got.charge(); c != m.charge() {
		t.Fatalf("charge() = %d, want %d for %d names (ADR 0068 §8)", c, m.charge(), len(m.kept))
	}
	for _, c := range m.stored.cookies {
		want, kept := m.change(c)
		if ch, ok := got.get(c); ok != kept || ok && ch != want {
			t.Fatalf("get(%#x) = %+v, %v, want %+v, %v (ADR 0068 §13)", c, ch, ok, want, kept)
		}
	}

	some := m.stored.cookies[rng.IntN(len(m.stored.cookies))]
	for _, after := range []uint64{0, some, some - 1, rng.Uint64N(1 << 63), math.MaxUint64} {
		var want, have []dir.Change
		for _, c := range m.keeps() {
			if ch, _ := m.change(c); c > after {
				want = append(want, ch)
			}
		}
		stop := rng.IntN(len(want) + 2)
		for ch := range got.ascend(after) {
			if len(have) == stop {
				break
			}
			have = append(have, ch)
		}
		if want = want[:min(stop, len(want))]; !slices.Equal(have, want) {
			t.Fatalf("ascend(%#x), stopped after %d, gave %+v, want %+v (ADR 0068 §13)", after, stop, have, want)
		}
	}

	around := []uint64{some, rng.Uint64N(1 << 63)}
	if keeps := m.keeps(); len(keeps) > 0 {
		around = append(around, keeps[rng.IntN(len(keeps))])
	}
	for _, c := range around {
		namesCheckSums(t, got, c, m.sums(c))
	}
	if s, want := got.sums(dir.Whole()), m.sums(some)[namesWays-1]; s != want {
		t.Fatalf("sums(Whole()) = %+v, want %+v (ADR 0068 §13)", s, want)
	}
}

// namesCheckSums compares the sums of all ranges around a cookie.
func namesCheckSums(t *testing.T, got *names, cookie uint64, want [namesWays]dir.Sums) {
	t.Helper()
	for b := range namesWays {
		r := namesAround(cookie, b)
		if s := got.sums(r); s != want[b] {
			t.Fatalf("sums(%+v) = %+v, want %+v (ADR 0068 §13)", r, s, want[b])
		}
	}
}

// namesPlaces are the sets of cookies that the random tests use.
func namesPlaces(rng *rand.Rand) []struct {
	what    string
	cookies []uint64
} {
	spread := []uint64{128, dir.LastCookie}
	for range 40 {
		spread = append(spread, 128+rng.Uint64N(1<<63-128))
	}
	var neighbours, oneHash, highest, chain []uint64
	for i := range uint64(32) {
		neighbours = append(neighbours, (0x5a5a5a5a5a0+i)<<7)
		oneHash = append(oneHash, 0x5a5a5a5a5a0<<7+i)
	}
	for range 16 {
		c := 128 + rng.Uint64N(1<<62-128)
		highest = append(highest, c, c|1<<62)
	}
	for b := range 56 {
		chain = append(chain, 1<<(b+7))
	}
	places := []struct {
		what    string
		cookies []uint64
	}{
		{"spread", spread},
		{"hashes that are neighbours", neighbours},
		{"cookies of one hash", oneHash},
		{"pairs that differ in the highest bit", highest},
		{"each range on one way", chain},
	}
	for i := range places {
		slices.Sort(places[i].cookies)
		places[i].cookies = slices.Compact(places[i].cookies)
	}
	return places
}

// namesEach runs a test for each of those sets, over a directory that stores every second name.
func namesEach(t *testing.T, seed uint64, run func(t *testing.T, rng *rand.Rand, stored *namesStored)) {
	t.Helper()
	for i, p := range namesPlaces(rand.New(rand.NewPCG(seed, 0))) {
		t.Run(p.what, func(t *testing.T) {
			rng := rand.New(rand.NewPCG(seed, uint64(i)+1))
			stored := &namesStored{rng.Uint64(), p.cookies, map[uint64]dir.Entry{}}
			for _, c := range p.cookies {
				if rng.IntN(2) == 0 {
					stored.entries[c] = namesEntry(rng, c)
				}
			}
			run(t, rng, stored)
		})
	}
}

// TestNamesAgainstAPlainMap covers random steps (ADR 0068 §8, §13).
func TestNamesAgainstAPlainMap(t *testing.T) {
	namesEach(t, 1, func(t *testing.T, rng *rand.Rand, stored *namesStored) {
		got, m := &names{}, newNamesModel(stored, nil)
		namesCheck(t, rng, got, m)
		for range 150 {
			m.both(rng, got, m.random(rng))
			namesCheck(t, rng, got, m)
		}
	})
}

// TestNamesThatComeAndGo: a name that came and went leaves nothing behind (ADR 0068 §13).
func TestNamesThatComeAndGo(t *testing.T) {
	namesEach(t, 2, func(t *testing.T, rng *rand.Rand, stored *namesStored) {
		got, m := &names{}, newNamesModel(stored, nil)
		for range 3 {
			for range 20 {
				m.both(rng, got, m.random(rng))
			}
			for len(m.kept) > 0 {
				keeps := m.keeps()
				back := map[uint64]dir.Entry{}
				for range 1 + rng.IntN(5) {
					c := keeps[rng.IntN(len(keeps))]
					back[c] = m.old(c)
				}
				m.both(rng, got, back)
				namesCheck(t, rng, got, m)
			}
			if got.len() != 0 || got.charge() != 0 {
				t.Fatalf("after the last name went: len() = %d and charge() = %d, want 0 and 0 (ADR 0068 §8)", got.len(), got.charge())
			}
			for _, c := range stored.cookies {
				namesCheckSums(t, got, c, [namesWays]dir.Sums{})
			}
		}
	})
}

// TestNamesPutUnder: the giving back takes the old entries of the sealed set and the new
// ones of the live set, and adds the nets of the splits (ADR 0068 §13).
func TestNamesPutUnder(t *testing.T) {
	namesEach(t, 3, func(t *testing.T, rng *rand.Rand, stored *namesStored) {
		live, m := &names{}, newNamesModel(stored, nil)
		for range 40 {
			sealed, below := live, m
			live, m = &names{}, newNamesModel(stored, below)
			for range rng.IntN(8) {
				m.both(rng, live, m.random(rng))
			}
			if rng.IntN(4) == 0 { // the live set takes all of the sealed one back
				back := map[uint64]dir.Entry{}
				for _, c := range stored.cookies {
					back[c] = stored.entries[c]
				}
				m.both(rng, live, back)
			}
			namesCheck(t, rng, live, m)

			c := stored.cookies[rng.IntN(len(stored.cookies))]
			var both [namesWays]dir.Sums
			for b := range both {
				r := namesAround(c, b)
				both[b] = namesAdd(sealed.sums(r), live.sums(r))
			}
			live.putUnder(sealed)
			m = m.merged()
			namesCheckSums(t, live, c, both)
			namesCheck(t, rng, live, m)
		}
	})
}

// namesMade is a new file with a name of 5 bytes.
func namesMade(cookie uint64) dir.Entry {
	return dir.Entry{Cookie: cookie, Number: 7, Type: vfs.TypeReg, Name: "hello"}
}

// TestNamesTakenBackByTheLiveSet: what a sealed set made and the live one removed leaves nothing.
func TestNamesTakenBackByTheLiveSet(t *testing.T) {
	const a = 0x10 << 7
	sealed, live := &names{}, &names{}
	sealed.apply([]dir.Change{{Cookie: a, New: namesMade(a)}}, []dir.Splits{{Made: [dir.MaxDepth]uint64{1 << 9}}})
	live.apply([]dir.Change{{Cookie: a, Old: namesMade(a)}}, []dir.Splits{{Undone: [dir.MaxDepth]uint64{1 << 9}}})
	if live.len() != 1 || live.charge() != 1024+5 {
		t.Errorf("a removal: len() = %d and charge() = %d, want 1 and %d (ADR 0068 §8)", live.len(), live.charge(), 1024+5)
	}
	live.putUnder(sealed)
	if live.len() != 0 || live.charge() != 0 {
		t.Errorf("after putUnder: len() = %d and charge() = %d, want 0 and 0 (ADR 0068 §13)", live.len(), live.charge())
	}
	namesCheckSums(t, live, a, [namesWays]dir.Sums{})
}

// TestNamesSplitsOfANameThatGoes: a range with several changes of a step is only in the
// Splits of the first (ADR 0068 §13), also if the set does not keep that name any more.
func TestNamesSplitsOfANameThatGoes(t *testing.T) {
	const a, b = 0x10 << 7, 0x11 << 7
	splits := func(level0, level1, level2 int64) [dir.MaxDepth]int64 {
		return [dir.MaxDepth]int64{level0, level1, level2}
	}
	check := func(n *names, start uint64, width uint8, want dir.Sums) {
		t.Helper()
		if got := n.sums(dir.Range{Start: start, Bits: width}); got != want {
			t.Errorf("sums(Range{%#x, %d}) = %+v, want %+v (ADR 0068 §13)", start, width, got, want)
		}
	}

	n := &names{}
	// a comes. The 8 hashes around it are split at level 1, and its own one at level 2.
	n.apply([]dir.Change{{Cookie: a, New: namesMade(a)}},
		[]dir.Splits{{Made: [dir.MaxDepth]uint64{0, 1 << 3, 1 << 0}}})
	check(n, 0x10, 0, dir.Sums{Bytes: 23, Count: 1, Splits: splits(0, 0, 1)})
	check(n, 0x10, 3, dir.Sums{Bytes: 23, Count: 1, Splits: splits(0, 1, 1)})

	// a goes and b comes. The range of both hashes is split at level 0, and only a has that.
	n.apply([]dir.Change{{Cookie: a, Old: namesMade(a)}, {Cookie: b, New: namesMade(b)}},
		[]dir.Splits{{Made: [dir.MaxDepth]uint64{1 << 1}, Undone: [dir.MaxDepth]uint64{0, 0, 1 << 0}}, {}})
	if _, ok := n.get(a); ok || n.len() != 1 {
		t.Errorf("the set keeps a: %v, and len() = %d, want false and 1 (ADR 0068 §13)", ok, n.len())
	}
	check(n, 0x10, 0, dir.Sums{})
	check(n, 0x11, 0, dir.Sums{Bytes: 23, Count: 1})
	check(n, 0x10, 1, dir.Sums{Bytes: 23, Count: 1, Splits: splits(1, 0, 0)})
	check(n, 0x10, 2, dir.Sums{Bytes: 23, Count: 1, Splits: splits(1, 0, 0)})
	check(n, 0x10, 3, dir.Sums{Bytes: 23, Count: 1, Splits: splits(1, 1, 0)})
	check(n, 0, 56, dir.Sums{Bytes: 23, Count: 1, Splits: splits(1, 1, 0)})
	if got := n.charge(); got != 1052+2*3072 {
		t.Errorf("charge() = %d, want %d (ADR 0068 §8)", got, 1052+2*3072)
	}

	n.apply([]dir.Change{{Cookie: b, Old: namesMade(b)}},
		[]dir.Splits{{Undone: [dir.MaxDepth]uint64{1 << 1, 1 << 3}}})
	if n.len() != 0 || n.charge() != 0 {
		t.Errorf("after both went: len() = %d and charge() = %d, want 0 and 0 (ADR 0068 §8)", n.len(), n.charge())
	}
	namesCheckSums(t, n, a, [namesWays]dir.Sums{})
	namesCheckSums(t, n, b, [namesWays]dir.Sums{})
}

// TestNamesSplitsOfAChangeThatIsNone: the first change in a range can be equal in itself, as for a
// Link and an Unlink of one name in one step. The set keeps no such name, and the splits that it
// carries count (ADR 0068 §13).
func TestNamesSplitsOfAChangeThatIsNone(t *testing.T) {
	const a, b = 0x10 << 7, 0x11 << 7
	for _, tc := range []struct {
		what string
		same dir.Entry
	}{
		{"no entry", dir.Entry{}},
		{"one stored entry", namesMade(a)},
	} {
		t.Run(tc.what, func(t *testing.T) {
			// The range of both hashes is split at level 0, and only the first change has that.
			n := &names{}
			n.apply([]dir.Change{{Cookie: a, Old: tc.same, New: tc.same}, {Cookie: b, New: namesMade(b)}},
				[]dir.Splits{{Made: [dir.MaxDepth]uint64{1 << 1}}, {}})
			if ch, ok := n.get(a); ok || n.len() != 1 {
				t.Errorf("get(a) = %+v, %v, and len() = %d, want false and 1: a is no change (ADR 0068 §13)", ch, ok, n.len())
			}
			want := dir.Change{Cookie: b, New: namesMade(b)}
			if ch, ok := n.get(b); !ok || ch != want {
				t.Errorf("get(b) = %+v, %v, want %+v and true (ADR 0068 §13)", ch, ok, want)
			}
			name := dir.Sums{Bytes: 23, Count: 1}
			split := name
			split.Splits[0] = 1
			for _, s := range []struct {
				r    dir.Range
				want dir.Sums
			}{
				{namesAround(a, 0), dir.Sums{}},
				{namesAround(b, 0), name},
				{namesAround(a, 1), split},
				{dir.Whole(), split},
			} {
				if got := n.sums(s.r); got != s.want {
					t.Errorf("sums(%+v) = %+v, want %+v (ADR 0068 §13)", s.r, got, s.want)
				}
			}
			if got := n.charge(); got != 1052+3072 {
				t.Errorf("charge() = %d, want %d: one name and one split (ADR 0068 §8)", got, 1052+3072)
			}
		})
	}
}

// TestNamesCharge has the charge of one name and of the splits that it adds (ADR 0068 §8).
func TestNamesCharge(t *testing.T) {
	const c = 0x1234 << 7
	for _, tc := range []struct {
		what   string
		splits dir.Splits
		want   int64
	}{
		{"no split", dir.Splits{}, 1052},
		{"a split at level 0", dir.Splits{Made: [dir.MaxDepth]uint64{1 << 20}}, 4124},
		{"a split at level 0 and one at level 1", dir.Splits{Made: [dir.MaxDepth]uint64{1 << 20, 1 << 30}}, 7196},
		{"a split less", dir.Splits{Undone: [dir.MaxDepth]uint64{1 << 20}}, 1052},
		{"one split more and one less", dir.Splits{Made: [dir.MaxDepth]uint64{1 << 20}, Undone: [dir.MaxDepth]uint64{0, 1 << 30}}, 1052},
	} {
		n := &names{}
		n.apply([]dir.Change{{Cookie: c, New: namesMade(c)}}, []dir.Splits{tc.splits})
		if got := n.charge(); got != tc.want {
			t.Errorf("%s: charge() = %d, want %d (ADR 0068 §8)", tc.what, got, tc.want)
		}
	}
}

// TestNamesManyReaders is for the race detector: nobody changes the set, and eight read it.
func TestNamesManyReaders(t *testing.T) {
	namesEach(t, 4, func(t *testing.T, rng *rand.Rand, stored *namesStored) {
		got, m := &names{}, newNamesModel(stored, nil)
		for range 40 {
			m.both(rng, got, m.random(rng))
		}
		keeps, charge := m.keeps(), m.charge()
		sums := map[uint64][namesWays]dir.Sums{}
		for _, c := range stored.cookies {
			sums[c] = m.sums(c)
		}
		var wg sync.WaitGroup
		for range 8 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for _, c := range stored.cookies {
					if _, ok := got.get(c); ok != slices.Contains(keeps, c) {
						t.Errorf("get(%#x) beside other readers = %v, want %v (ADR 0068 §8)", c, ok, !ok)
					}
					for b, want := range sums[c] {
						if s := got.sums(namesAround(c, b)); s != want {
							t.Errorf("sums(%+v) beside other readers = %+v, want %+v (ADR 0068 §13)", namesAround(c, b), s, want)
						}
					}
				}
				var have []uint64
				for ch := range got.ascend(0) {
					have = append(have, ch.Cookie)
				}
				if !slices.Equal(have, keeps) {
					t.Errorf("ascend(0) beside other readers gave %#x, want %#x (ADR 0068 §8)", have, keeps)
				}
				if got.len() != len(keeps) || got.charge() != charge {
					t.Errorf("beside other readers: len() = %d and charge() = %d, want %d and %d (ADR 0068 §8)", got.len(), got.charge(), len(keeps), charge)
				}
			}()
		}
		wg.Wait()
	})
}

// namesFastest is the shortest time of ten runs, so a pause of the machine does not count.
func namesFastest(run func()) time.Duration {
	best := time.Duration(math.MaxInt64)
	for range 10 {
		start := time.Now()
		run()
		best = min(best, time.Since(start))
	}
	return best
}

// TestNamesSumsTakeTimeByTheDepth: Missing asks for up to 57 ranges for each place, and a
// set can have very many names (ADR 0068 §13).
func TestNamesSumsTakeTimeByTheDepth(t *testing.T) {
	const count = 100_000
	rng := rand.New(rand.NewPCG(5, 0))
	seen := map[uint64]bool{}
	var cookies []uint64
	for len(cookies) < count {
		if c := 128 + rng.Uint64N(1<<63-128); !seen[c] {
			seen[c] = true
			cookies = append(cookies, c)
		}
	}
	n := &names{}
	for chunk := range slices.Chunk(cookies, 100) {
		slices.Sort(chunk)
		var step []dir.Change
		for _, c := range chunk {
			step = append(step, dir.Change{Cookie: c, New: namesMade(c)})
		}
		n.apply(step, make([]dir.Splits, len(step)))
	}
	if got, want := n.sums(dir.Whole()), (dir.Sums{Bytes: 23 * count, Count: count}); got != want {
		t.Fatalf("sums(Whole()) = %+v, want %+v (ADR 0068 §13)", got, want)
	}
	for _, c := range cookies[:10] {
		took := namesFastest(func() {
			for b := range namesWays {
				if n.sums(namesAround(c, b)).Count < 1 {
					t.Errorf("sums(%+v) counts no name, want at least that of %#x (ADR 0068 §13)", namesAround(c, b), c)
				}
			}
		})
		if took >= time.Millisecond {
			t.Errorf("sums of %d ranges of %d names took %v, want less than 1ms (ADR 0068 §13)", namesWays, count, took)
		}
	}
	took := namesFastest(func() {
		for range 100 {
			if got := n.charge(); got != 1052*count {
				t.Errorf("charge() = %d, want %d (ADR 0068 §8)", got, 1052*count)
			}
		}
	})
	if took >= 5*time.Millisecond {
		t.Errorf("100 calls of charge() for %d names took %v, want less than 5ms: it does not go through the names (ADR 0068 §8)", count, took)
	}
}
