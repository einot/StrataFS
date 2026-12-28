package change

// The charge for the new nodes of a file (ADR 0068 §8, "A new node": its length and
// 1 KiB). The type is not exported, so this file is inside the package. The names of its
// helpers begin with slow, to stay clear of the names of the code.

import (
	"math/rand/v2"
	"slices"
	"testing"
)

const (
	// slowLeafSlots is the slots below a node of level 0.
	slowLeafSlots = 1638
	// slowMiddleSlots is the slots of one key of level 1: 1,024 nodes of level 0.
	slowMiddleSlots = 1024 * 1638
	// slowTopSlots is the largest tree without level 2.
	slowTopSlots = 1310 * 1638
	// slowMostSlots is the largest tree.
	slowMostSlots = 1 << 31
)

// slowSizes are the sizes of the table by hand.
var slowSizes = []uint64{0, 1, 2, 1638, 1639, 2_145_780, 2_145_781, slowMostSlots}

// slowNodes is the table as a plain program: the set of keys of each level.
type slowNodes [3]map[uint64]bool

// slowWidth is the slots of one key of each level. Level 2 has one key for all.
var slowWidth = [3]uint64{slowLeafSlots, slowMiddleSlots, 1 << 62}

func (s *slowNodes) add(slot uint64) {
	for level, width := range slowWidth {
		if s[level] == nil {
			s[level] = make(map[uint64]bool)
		}
		s[level][slot/width] = true
	}
}

func (s *slowNodes) cut(slots uint64) {
	for level, width := range slowWidth {
		for key := range s[level] {
			if key*width >= slots {
				delete(s[level], key)
			}
		}
	}
}

func (s *slowNodes) join(o *slowNodes) {
	for level := range slowWidth {
		for key := range o[level] {
			if s[level] == nil {
				s[level] = make(map[uint64]bool)
			}
			s[level][key] = true
		}
	}
}

func (s *slowNodes) charge(slots uint64) int64 {
	up := func(size uint64) int64 { return int64(min(1310, (slots+size-1)/size)) }
	var sum int64
	if slots > 1 {
		sum += int64(len(s[0])) * (16 + 40*int64(min(1638, slots)) + 1024)
	}
	if slots > slowLeafSlots {
		sum += int64(len(s[1])) * (16 + 50*up(slowLeafSlots) + 1024)
	}
	if slots > slowTopSlots {
		sum += int64(len(s[2])) * (16 + 50*up(slowMiddleSlots) + 1024)
	}
	return sum
}

// slowCharges is the charge at each of slowSizes. Together they show how many keys each
// level has.
func slowCharges(c *newNodes) []int64 {
	var all []int64
	for _, n := range slowSizes {
		all = append(all, c.charge(n))
	}
	return all
}

// slowAdded is a newNodes with some places.
func slowAdded(places ...uint64) *newNodes {
	c := new(newNodes)
	for _, slot := range places {
		c.add(slot)
	}
	return c
}

// TestNewNodesByHand covers the charge at each size where it changes (ADR 0068 §8). The
// second list has two keys in level 0, two in level 1 and one in level 2. The size of
// the tree does not change which keys are there.
func TestNewNodesByHand(t *testing.T) {
	for _, tc := range []struct {
		what   string
		places []uint64
		want   []int64 // at each of slowSizes
	}{
		{"no place", nil, []int64{0, 0, 0, 0, 0, 0, 0, 0}},
		{"one place", []uint64{0}, []int64{0, 0, 1120, 66_560, 67_700, 133_100, 134_240, 198_190}},
		{"two places far apart", []uint64{0, slowMostSlots - 1}, []int64{0, 0, 2240, 133_120, 135_400, 266_200, 267_340, 331_290}},
	} {
		c := slowAdded(tc.places...)
		for i, n := range slowSizes {
			if got := c.charge(n); got != tc.want[i] {
				t.Errorf("%s: charge(%d) = %d, want %d (ADR 0068 §8)", tc.what, n, got, tc.want[i])
			}
			if got := new(newNodes).with(tc.places, n); got != tc.want[i] {
				t.Errorf("%s: with(%v, %d) of an empty one = %d, want %d (ADR 0068 §8)", tc.what, tc.places, n, got, tc.want[i])
			}
		}
	}
}

// TestNewNodesBorders has two places on one side and on both sides of each border of a
// key, in the largest tree (ADR 0068 §8).
func TestNewNodesBorders(t *testing.T) {
	const (
		one      = 198_190 // one key in each level
		twoLeafs = 264_750 // two keys in level 0
		twoBoth  = 331_290 // two keys in level 0, and two in level 1
	)
	for _, tc := range []struct {
		a, b uint64
		want int64
	}{
		{7, 7, one},
		{0, 1637, one},
		{1637, 1638, twoLeafs},
		{1638, 3275, one},
		{3275, 3276, twoLeafs},
		{0, 1_677_311, twoLeafs},
		{1_677_311, 1_677_312, twoBoth},
		{1_677_312, 1_678_949, one},
		{1_677_312, 3_354_623, twoLeafs},
		{3_354_623, 3_354_624, twoBoth},
		{0, slowMostSlots - 1, twoBoth},
	} {
		if got := slowAdded(tc.a, tc.b).charge(slowMostSlots); got != tc.want {
			t.Errorf("charge(2^31) with the places %d and %d = %d, want %d (ADR 0068 §8)", tc.a, tc.b, got, tc.want)
		}
		if got := slowAdded(tc.b, tc.a).charge(slowMostSlots); got != tc.want {
			t.Errorf("charge(2^31) with the places %d and %d = %d, want %d (ADR 0068 §8)", tc.b, tc.a, got, tc.want)
		}
		if got := slowAdded(tc.a).with([]uint64{tc.b}, slowMostSlots); got != tc.want {
			t.Errorf("with(%d, 2^31) after add(%d) = %d, want %d (ADR 0068 §8)", tc.b, tc.a, got, tc.want)
		}
	}
}

// TestNewNodesCut covers cut by hand. It judges each level alone, by the first slot of
// each key (ADR 0068 §8).
func TestNewNodesCut(t *testing.T) {
	for _, tc := range []struct {
		what   string
		places []uint64
		cut    uint64
		slots  uint64
		want   int64
	}{
		{"key 0 of level 1 stays alone", []uint64{2000}, 1000, 5000, 1240},
		{"key 1 of level 0 begins before the cut", []uint64{1700}, 1650, 5000, 67_800},
		{"key 1 of level 0 begins at the cut", []uint64{1638}, 1638, 5000, 1240},
		{"key 1 of level 0 begins just before the cut", []uint64{1638}, 1639, 5000, 67_800},
		{"key 1 of level 1 begins at the cut", []uint64{1_677_312}, 1_677_312, slowMostSlots, 65_090},
		{"key 1 of level 1 begins just before the cut", []uint64{1_677_312}, 1_677_313, slowMostSlots, 198_190},
		{"only the keys after the cut go", []uint64{0, slowMostSlots - 1}, 5000, slowMostSlots, 198_190},
		{"the keys 0 stay at a cut to 1", []uint64{0}, 1, slowMostSlots, 198_190},
		{"level 2 stays at a cut to 1", []uint64{slowMostSlots - 1}, 1, slowMostSlots, 65_090},
		{"a cut to 0 forgets all", []uint64{0, 5000, slowMostSlots - 1}, 0, slowMostSlots, 0},
		{"a cut of nothing", nil, 0, slowMostSlots, 0},
	} {
		c := slowAdded(tc.places...)
		c.cut(tc.cut)
		if got := c.charge(tc.slots); got != tc.want {
			t.Errorf("%s: charge(%d) after cut(%d) = %d, want %d (ADR 0068 §8)", tc.what, tc.slots, tc.cut, got, tc.want)
		}
	}

	c := slowAdded(0)
	c.cut(0)
	c.add(0)
	if got := c.charge(slowMostSlots); got != 198_190 {
		t.Errorf("charge(2^31) after cut(0) and add(0) = %d, want 198190 (ADR 0068 §8)", got)
	}
}

// TestNewNodesJoin covers join: a key of both counts one time, and the other one stays
// as it is, also when either of them changes later (ADR 0068 §8).
func TestNewNodesJoin(t *testing.T) {
	c, o := slowAdded(0, 1638), slowAdded(1639, 1_677_312)
	before := slowCharges(o)
	c.join(o)
	// The keys 0, 1 and 1,024 of level 0, the keys 0 and 1 of level 1, and level 2.
	const joined = 3*66_560 + 2*66_540 + 65_090
	if got := c.charge(slowMostSlots); got != joined {
		t.Errorf("charge(2^31) after join = %d, want %d (ADR 0068 §8)", got, joined)
	}
	if got := slowCharges(o); !slices.Equal(got, before) {
		t.Errorf("join changed the other one: its charges are %v, want %v (ADR 0068 §8)", got, before)
	}

	c.add(slowMostSlots - 1)
	c.cut(1)
	if got := slowCharges(o); !slices.Equal(got, before) {
		t.Errorf("a change after join changed the other one: its charges are %v, want %v (ADR 0068 §8)", got, before)
	}
	after := slowCharges(c)
	o.add(slowMostSlots - 1)
	o.cut(0)
	if got := slowCharges(c); !slices.Equal(got, after) {
		t.Errorf("a change of the other one after join shows: the charges are %v, want %v (ADR 0068 §8)", got, after)
	}

	// An empty one on either side, and then a change of the source.
	var empty, d newNodes
	d.join(&empty)
	if got := d.charge(slowMostSlots); got != 0 {
		t.Errorf("charge(2^31) after join of two empty ones = %d, want 0 (ADR 0068 §8)", got)
	}
	e := slowAdded(0)
	d.join(e)
	e.join(&empty)
	e.add(1638)
	if got := d.charge(slowMostSlots); got != 198_190 {
		t.Errorf("charge(2^31) of an empty one after join = %d, want 198190 (ADR 0068 §8)", got)
	}
	if got := e.charge(slowMostSlots); got != 264_750 {
		t.Errorf("charge(2^31) after join of an empty one and add = %d, want 264750 (ADR 0068 §8)", got)
	}
}

// TestNewNodesWith covers with: it changes nothing, and is add and then charge
// (ADR 0068 §8).
func TestNewNodesWith(t *testing.T) {
	for _, places := range [][]uint64{
		nil,
		{0},
		{1638},
		{1638, 1639, 1638},
		{1_677_312, 0, 1637, 1638},
		{slowMostSlots - 1, 5000, 5000, 1_677_311},
	} {
		for _, start := range [][]uint64{nil, {0}, {1638, 1_677_312}} {
			c, added := slowAdded(start...), slowAdded(start...)
			for _, slot := range places {
				added.add(slot)
			}
			before, given := slowCharges(c), slices.Clone(places)
			for _, n := range slowSizes {
				if got, want := c.with(places, n), added.charge(n); got != want {
					t.Errorf("with(%v, %d) after the places %v = %d, want %d as add and charge give (ADR 0068 §8)", given, n, start, got, want)
				}
			}
			if got := slowCharges(c); !slices.Equal(got, before) {
				t.Errorf("with(%v) after the places %v changed the charges to %v, want %v (ADR 0068 §8)", given, start, got, before)
			}
			if !slices.Equal(places, given) {
				t.Errorf("with changed its list to %v, want %v (ADR 0068 §8)", places, given)
			}
		}
	}
}

// TestNewNodesAgainstTheModel makes random calls on three newNodes, and compares each
// charge with that of the sets of keys (ADR 0068 §8).
func TestNewNodesAgainstTheModel(t *testing.T) {
	const rounds = 20_000
	rng := rand.New(rand.NewPCG(68, 5))
	var c [3]newNodes
	var s [3]slowNodes

	// place is a slot in the largest tree, often next to the border of a key.
	place := func() uint64 {
		switch rng.IntN(6) {
		case 0:
			return rng.Uint64N(10_000)
		case 1:
			return rng.Uint64N(slowMostSlots)
		case 2:
			return (1+rng.Uint64N(1280))*slowMiddleSlots - rng.Uint64N(2)
		case 3:
			return (1+rng.Uint64N(4))*slowMiddleSlots + rng.Uint64N(5000)
		default:
			return (1+rng.Uint64N(20))*slowLeafSlots - rng.Uint64N(2)
		}
	}
	size := func() uint64 {
		switch rng.IntN(3) {
		case 0:
			return slowSizes[rng.IntN(len(slowSizes))]
		case 1:
			return rng.Uint64N(5000)
		default:
			return place() + rng.Uint64N(2)
		}
	}

	cuts, left := 0, 0
	for round := range rounds {
		i := rng.IntN(len(c))
		what := "add"
		switch k := rng.IntN(20); {
		case k < 12:
			slot := place()
			c[i].add(slot)
			s[i].add(slot)
		case k < 15:
			what = "cut"
			slots := size()
			if len(s[i][0]) > 0 {
				cuts++
			}
			c[i].cut(slots)
			s[i].cut(slots)
			if len(s[i][0]) > 0 {
				left++
			}
		case k < 16:
			what = "join"
			j := (i + 1 + rng.IntN(len(c)-1)) % len(c)
			c[i].join(&c[j])
			s[i].join(&s[j])
		default:
			what = "with"
			var places []uint64
			for range rng.IntN(8) {
				places = append(places, place())
			}
			if len(places) > 1 && rng.IntN(2) == 0 {
				places[0] = places[len(places)-1]
			}
			var added newNodes
			var model slowNodes
			added.join(&c[i])
			model.join(&s[i])
			for _, slot := range places {
				added.add(slot)
				model.add(slot)
			}
			n := size()
			got, sum, want := c[i].with(places, n), added.charge(n), model.charge(n)
			if got != want || sum != want {
				t.Fatalf("round %d: with(%v, %d) = %d, and add and then charge = %d, want %d (ADR 0068 §8)", round, places, n, got, sum, want)
			}
		}
		for j := range c {
			for _, n := range []uint64{2, slowMostSlots, size()} {
				if got, want := c[j].charge(n), s[j].charge(n); got != want {
					t.Fatalf("round %d, after %s on number %d: charge(%d) of number %d = %d, want %d (ADR 0068 §8)", round, what, i, n, j, got, want)
				}
			}
		}
	}
	if cuts == 0 || left == 0 {
		t.Errorf("%d cuts of keys, and %d left some: this test then shows too little", cuts, left)
	}
}
