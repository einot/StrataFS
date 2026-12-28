package change

// The map of the changed chunks of a file, by slot, with the count of zeros by range
// (ADR 0068 §8, "A chunk"). The type is not exported, so this file is inside the
// package. The names of its helpers begin with slow, to stay clear of the names of the
// code.

import (
	"math"
	"math/rand/v2"
	"slices"
	"sync"
	"testing"
	"time"
)

// slowSlot is what the model keeps of a slot.
type slowSlot struct {
	value  int
	isZero bool
}

// slowSlots is the map as a plain program: a Go map, and its keys in order.
type slowSlots struct {
	slots map[uint64]slowSlot
	order []uint64
}

func (s *slowSlots) put(slot uint64, v int, isZero bool) {
	if s.slots == nil {
		s.slots = make(map[uint64]slowSlot)
	}
	if i, ok := slices.BinarySearch(s.order, slot); !ok {
		s.order = slices.Insert(s.order, i, slot)
	}
	s.slots[slot] = slowSlot{v, isZero}
}

func (s *slowSlots) remove(slot uint64) {
	if i, ok := slices.BinarySearch(s.order, slot); ok {
		s.order = slices.Delete(s.order, i, i+1)
		delete(s.slots, slot)
	}
}

// between is the slots from first to end, without end, and how many are marked.
func (s *slowSlots) between(first, end uint64) (in []uint64, zeros uint64) {
	for _, slot := range s.order {
		if slot >= first && slot < end {
			in = append(in, slot)
			if s.slots[slot].isZero {
				zeros++
			}
		}
	}
	return in, zeros
}

// slowSame compares one slot.
func slowSame(t *testing.T, m *slotMap[int], s *slowSlots, slot uint64) {
	t.Helper()
	want, there := s.slots[slot]
	if v, ok := m.get(slot); v != want.value || ok != there {
		t.Errorf("get(%d) = %d, %v, want %d, %v (ADR 0068 §8)", slot, v, ok, want.value, there)
	}
	if got := m.len(); got != len(s.order) {
		t.Errorf("len() = %d, want %d (ADR 0068 §8)", got, len(s.order))
	}
}

// slowSameRange compares zeros and ascend for one range. A second loop stops after
// stop slots, if there are that many.
func slowSameRange(t *testing.T, m *slotMap[int], s *slowSlots, first, end uint64, stop int) {
	t.Helper()
	want, zeros := s.between(first, end)
	if got := m.zeros(first, end); got != zeros {
		t.Errorf("zeros(%d, %d) = %d, want %d (ADR 0068 §8)", first, end, got, zeros)
	}
	n := 0
	for slot, v := range m.ascend(first, end) {
		if n == len(want) {
			t.Errorf("ascend(%d, %d) gives slot %d after all %d slots (ADR 0068 §8)", first, end, slot, n)
			return
		}
		if slot != want[n] || v != s.slots[want[n]].value {
			t.Errorf("ascend(%d, %d) gives slot %d with %d at place %d, want slot %d with %d (ADR 0068 §8)",
				first, end, slot, v, n, want[n], s.slots[want[n]].value)
			return
		}
		n++
	}
	if n != len(want) {
		t.Errorf("ascend(%d, %d) gives %d slots, want %d (ADR 0068 §8)", first, end, n, len(want))
		return
	}
	if stop < 1 || stop > len(want) {
		return
	}
	// The runtime panics if ascend goes on after the break.
	n = 0
	for slot := range m.ascend(first, end) {
		if slot != want[n] {
			t.Errorf("ascend(%d, %d) that stops gives slot %d at place %d, want %d (ADR 0068 §8)", first, end, slot, n, want[n])
		}
		n++
		if n == stop {
			break
		}
	}
	if n != stop {
		t.Errorf("ascend(%d, %d) gives %d slots before a stop after %d (ADR 0068 §8)", first, end, n, stop)
	}
}

// slowPools gives the slots that the random calls use.
func slowPools(rng *rand.Rand) map[string][]uint64 {
	var dense, scattered, edges []uint64
	for i := range uint64(300) {
		dense = append(dense, i)
		scattered = append(scattered, rng.Uint64()>>rng.IntN(64))
	}
	for i := range uint64(4) {
		edges = append(edges, i, math.MaxUint64-i)
	}
	for bit := 2; bit < 64; bit++ {
		edges = append(edges, 1<<bit-1, 1<<bit)
	}
	mixed := slices.Concat(dense[:100], scattered[:100], edges)
	for i := range uint64(100) {
		mixed = append(mixed, 1<<40+i, math.MaxUint64-i)
	}
	return map[string][]uint64{"dense": dense, "scattered": scattered, "edges": edges, "mixed": mixed}
}

// TestSlotMapAgainstTheModel makes random calls, and compares each result with a Go map
// and a sorted slice (ADR 0068 §8).
func TestSlotMapAgainstTheModel(t *testing.T) {
	const rounds = 3000
	for name, pool := range slowPools(rand.New(rand.NewPCG(68, 1))) {
		t.Run(name, func(t *testing.T) {
			rng := rand.New(rand.NewPCG(68, 2))
			var m slotMap[int]
			var s slowSlots
			random := func() uint64 { return pool[rng.IntN(len(pool))] }
			bound := func() uint64 {
				switch rng.IntN(8) {
				case 0:
					return 0
				case 1:
					return math.MaxUint64
				case 2:
					return rng.Uint64() >> rng.IntN(64)
				case 3:
					return random() + 1 // 0 after the last slot
				default:
					return random()
				}
			}
			marks, reversed, stops := 0, 0, 0
			for round := range rounds {
				slot := random()
				// Mostly puts, then mostly removals, and again.
				puts := 7
				if round/500%2 == 1 {
					puts = 3
				}
				if rng.IntN(10) < puts {
					isZero := rng.IntN(2) == 0
					if old, ok := s.slots[slot]; ok && old.isZero != isZero {
						marks++
					}
					m.put(slot, round+1, isZero)
					s.put(slot, round+1, isZero)
				} else {
					m.remove(slot)
					s.remove(slot)
				}
				slowSame(t, &m, &s, slot)
				slowSame(t, &m, &s, bound())

				first, end := bound(), bound()
				if first > end {
					reversed++
				}
				stop := 1 + rng.IntN(20)
				if in, _ := s.between(first, end); stop < len(in) {
					stops++
				}
				slowSameRange(t, &m, &s, first, end, stop)
				slowSameRange(t, &m, &s, first, first, 0)
				if t.Failed() {
					t.Fatalf("round %d, with %d slots", round, len(s.order))
				}
			}
			if marks == 0 || reversed == 0 || stops == 0 {
				t.Errorf("%d changed marks, %d reversed ranges, %d early stops: this test then shows too little", marks, reversed, stops)
			}

			// Down to nothing, in a random order.
			left := slices.Clone(s.order)
			rng.Shuffle(len(left), func(i, j int) { left[i], left[j] = left[j], left[i] })
			for _, slot := range left {
				m.remove(slot)
				s.remove(slot)
				slowSame(t, &m, &s, slot)
				slowSameRange(t, &m, &s, 0, math.MaxUint64, 1)
				if t.Failed() {
					t.Fatalf("on the way down, with %d slots", len(s.order))
				}
			}
			if got := m.len(); got != 0 {
				t.Errorf("len() = %d after the removal of all, want 0 (ADR 0068 §8)", got)
			}

			// It is still of use.
			m.put(pool[0], 5, true)
			s.put(pool[0], 5, true)
			slowSame(t, &m, &s, pool[0])
			slowSameRange(t, &m, &s, 0, math.MaxUint64, 1)
		})
	}
}

// TestSlotMapEmpty covers the zero value (ADR 0068 §8).
func TestSlotMapEmpty(t *testing.T) {
	var m slotMap[int]
	var s slowSlots
	for _, slot := range []uint64{0, 1, math.MaxUint64} {
		slowSame(t, &m, &s, slot)
		m.remove(slot)
		slowSame(t, &m, &s, slot)
		slowSameRange(t, &m, &s, 0, slot, 0)
		slowSameRange(t, &m, &s, slot, 0, 0)
	}
}

// TestSlotMapMarks changes the mark of a slot by hand (ADR 0068 §8).
func TestSlotMapMarks(t *testing.T) {
	var m slotMap[string]
	zeros := func(what string, first, end, want uint64) {
		t.Helper()
		if got := m.zeros(first, end); got != want {
			t.Errorf("%s: zeros(%d, %d) = %d, want %d (ADR 0068 §8)", what, first, end, got, want)
		}
	}
	m.put(5, "a", true)
	zeros("a marked slot", 0, 10, 1)
	zeros("the range begins at the slot", 5, 6, 1)
	zeros("the range ends at the slot", 0, 5, 0)
	zeros("the range begins after the slot", 6, 10, 0)
	zeros("a reversed range", 10, 0, 0)
	m.put(5, "b", true)
	zeros("marked again", 0, 10, 1)
	m.put(5, "c", false)
	zeros("no longer marked", 0, 10, 0)
	if v, ok := m.get(5); v != "c" || !ok || m.len() != 1 {
		t.Errorf("get(5) = %q, %v with len() %d, want \"c\", true with 1 (ADR 0068 §8)", v, ok, m.len())
	}
	m.put(5, "d", true)
	zeros("marked once more", 0, 10, 1)
	m.remove(5)
	zeros("removed", 0, 10, 0)

	// No range has the last slot in it, since the end is not part of a range.
	m.put(0, "first", true)
	m.put(math.MaxUint64, "last", true)
	zeros("both ends", 0, math.MaxUint64, 1)
	zeros("the last slot", math.MaxUint64, math.MaxUint64, 0)
	if v, ok := m.get(math.MaxUint64); v != "last" || !ok || m.len() != 2 {
		t.Errorf("get(MaxUint64) = %q, %v with len() %d, want \"last\", true with 2 (ADR 0068 §8)", v, ok, m.len())
	}
}

// TestSlotMapReaders has many readers at once, for the race detector (ADR 0068 §8).
func TestSlotMapReaders(t *testing.T) {
	var m slotMap[int]
	var s slowSlots
	rng := rand.New(rand.NewPCG(68, 3))
	for i := range 1000 {
		slot := uint64(i)
		if i%2 == 1 {
			slot = rng.Uint64()
		}
		m.put(slot, i+1, i%3 == 0)
		s.put(slot, i+1, i%3 == 0)
	}
	var wg sync.WaitGroup
	for reader := range uint64(8) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			rng := rand.New(rand.NewPCG(68, 10+reader))
			for range 200 {
				first, end := s.order[rng.IntN(len(s.order))], s.order[rng.IntN(len(s.order))]
				slowSame(t, &m, &s, first)
				slowSameRange(t, &m, &s, first, end, 1+rng.IntN(10))
			}
		}()
	}
	wg.Wait()
}

// TestSlotMapZerosIsFast asks zeros of a large map very often. Each range has more than
// half of all slots in it. A loop over them would take 5 x 10^10 steps or more, so a
// minute or so without the race detector. About 64 steps for each call are 10^7 steps in
// all, which take well below the limit also with it (ADR 0068 §8).
func TestSlotMapZerosIsFast(t *testing.T) {
	const slots, calls, limit = 1_000_000, 100_000, 10 * time.Second
	rng := rand.New(rand.NewPCG(68, 4))
	var m slotMap[int]

	// Half of the slots are dense, and half are scattered above them.
	const dense = slots / 2
	for i := range uint64(dense) {
		m.put(i, 1, i%3 == 0)
	}
	used := make(map[uint64]bool, slots-dense)
	scattered := make([]uint64, 0, slots-dense)
	for len(scattered) < slots-dense {
		if slot := rng.Uint64(); slot >= dense && !used[slot] {
			used[slot] = true
			scattered = append(scattered, slot)
			m.put(slot, 2, slot%3 == 0)
		}
	}
	if got := m.len(); got != slots {
		t.Fatalf("len() = %d, want %d (ADR 0068 §8)", got, slots)
	}

	slices.Sort(scattered)
	// before[i] is how many of the first i scattered slots are marked.
	before := make([]uint64, len(scattered)+1)
	for i, slot := range scattered {
		before[i+1] = before[i]
		if slot%3 == 0 {
			before[i+1]++
		}
	}
	type query struct{ first, end, want uint64 }
	queries := make([]query, calls)
	for i := range queries {
		first, end := rng.Uint64N(1000), math.MaxUint64-rng.Uint64()>>2
		at, _ := slices.BinarySearch(scattered, end)
		// The marked slots below n in the dense half are (n+2)/3.
		queries[i] = query{first, end, uint64(dense+2)/3 - (first+2)/3 + before[at]}
	}

	begin := time.Now()
	for i, q := range queries {
		if got := m.zeros(q.first, q.end); got != q.want {
			t.Fatalf("zeros(%d, %d) = %d, want %d (ADR 0068 §8)", q.first, q.end, got, q.want)
		}
		if i%100 == 99 && time.Since(begin) > limit {
			t.Fatalf("%d of %d calls of zeros on %d slots took more than %v: it must not look at each slot (ADR 0068 §8)", i+1, calls, slots, limit)
		}
	}
	t.Logf("%d calls of zeros on %d slots took %v", calls, slots, time.Since(begin))
}
