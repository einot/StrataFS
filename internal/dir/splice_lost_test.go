package dir

// Spec: ADR 0066 §11 (what Splice does with a lost block, and LostError), §8 (which
// changes a point then leaves out) and §12 (tests 25 and 26). ADR 0067 §3 and §13 (test
// 36, of directories): a block of a version that strata does not know is lost too.

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"testing"

	"strata/internal/block"
	"strata/internal/seal"
)

// cutLoss is a way in which a block is lost: missing, damaged, or of a version that strata
// does not know (§8).
type cutLoss struct {
	name  string
	match error // what the error of the block matches
}

func cutLosses() []cutLoss {
	return []cutLoss{
		{"missing", block.ErrMissing},
		{"damaged", block.ErrDamaged},
		{"malformed", ErrMalformed},
		{"newer", seal.ErrNewer},
	}
}

// rule is the rule that the bytes of a lost block break, if its Fetch succeeds.
func (how cutLoss) rule() Rule {
	if how.match == seal.ErrNewer {
		return RuleVersion
	}
	return RuleReserved
}

// lose makes b a lost block. It returns the error of its Fetch, or nil if Fetch
// succeeds and the bytes break the rule of how.
func (w *cutDir) lose(b fakeBlock, how cutLoss) error {
	switch how.match {
	case ErrMalformed:
		w.f.spoil(b.ref, rulesPatch(w.blocks[b.ref], 8, 1))
		return nil
	case seal.ErrNewer:
		w.f.spoil(b.ref, rulesPatch(w.blocks[b.ref], 4, fakeLater))
		return nil
	}
	err := fmt.Errorf("the block of level %d with %+v: %w", b.level, b.r, how.match)
	w.f.fail(b.ref, err)
	return err
}

// lost makes a change that must give a *LostError with these ranges. first is the
// first lost block, how it was lost, and cause what lose returned for it.
func (w *cutDir) lost(changes []Change, join bool, ranges []Range, first fakeBlock, how cutLoss, cause error) {
	w.t.Helper()
	err := w.refused(changes)
	var lost *LostError
	if !errors.As(err, &lost) {
		w.t.Fatalf("%s: ADR 0066 §11: Splice = %v, want a *LostError", w.hint, err)
	}
	if lost.Join != join {
		w.t.Errorf("%s: ADR 0066 §8: Join is %v, want %v", w.hint, lost.Join, join)
	}
	if !slices.Equal(lost.Ranges, ranges) {
		w.t.Errorf("%s: ADR 0066 §11: Ranges are %+v, want %+v", w.hint, lost.Ranges, ranges)
	}
	if !errors.Is(err, how.match) {
		w.t.Errorf("%s: ADR 0066 §11: %v does not match %v", w.hint, err, how.match)
	}
	if lost.Unwrap() != lost.Err {
		w.t.Errorf("%s: ADR 0066 §11: Unwrap gives %v, want Err", w.hint, lost.Unwrap())
	}
	if cause != nil {
		if lost.Err != cause {
			w.t.Errorf("%s: ADR 0066 §11: Err is %v, want that of the first lost block: %v", w.hint, lost.Err, cause)
		}
		return
	}
	var bad *MalformedError
	if !errors.As(lost.Err, &bad) {
		w.t.Fatalf("%s: ADR 0066 §11: Err is %v, want a *MalformedError", w.hint, lost.Err)
	}
	if bad.Ref != first.ref || bad.Rule != how.rule() {
		w.t.Errorf("%s: ADR 0066 §11: Err is %v, want %v of the first lost block %v", w.hint, bad, how.rule(), first.ref)
	}
	// The *LostError itself is judged, since a caller matches that one.
	if wrong := fakeSort(err, fakeLater); wrong != "" {
		w.t.Errorf("%s: ADR 0067 §12: the error is %v, but %s", w.hint, err, wrong)
	}
}

// cutWayRule is the first two rows of the table of §8, "It leaves out these changes".
type cutWayRule struct {
	join   bool
	ranges []Range
}

// inWay reports for a change if §8 leaves it out after this error.
func (e cutWayRule) inWay(c Change) bool {
	for _, r := range e.ranges {
		if cutHolds(r, c.Cookie>>7) {
			return !e.join || c.Shrinks()
		}
	}
	return false
}

// cutSide is a lost block B beside a block A, both halves of the lower half of Ω.
type cutSide struct {
	name  string
	level int // of A and B
	node  int
	make  func(m *cutMaker) (entries []Entry, sound map[string][]Change, bad map[string][]Change)
}

func cutSides() []cutSide {
	leaf := func(m *cutMaker) ([]Entry, map[string][]Change, map[string][]Change) {
		// A has 65 bytes, and B 60. A leaf holds 100.
		a1, a2 := m.entry(cutAt(0), 0, 45), m.entry(cutAt(1), 0, 20)
		b1, b2 := m.entry(cutAt(4), 0, 30), m.entry(cutAt(5), 0, 30)
		c, d := m.pair(cutAt(8)), m.pair(cutAt(12))
		more := cutAdd(m.entry(cutAt(2), 0, 20))
		sound := map[string][]Change{
			"a removal after which P does not fit":   cutGone(a2),
			"a create":                               more,
			"a replace of equal length":              cutSwap(a1, m.entry(cutAt(0), 0, 45)),
			"a replace of the number":                cutSwap(a1, cutNumber(a1)),
			"a shorter name, and P does not fit":     cutSwap(a1, m.entry(cutAt(0), 0, 41)),
			"a removal that leaves nothing beside B": cutGone(a1, a2),
		}
		bad := map[string][]Change{
			"a removal after which P fits":  cutGone(a1),
			"a shorter name, and P fits":    cutSwap(a1, m.entry(cutAt(0), 0, 20)),
			"a removal among other changes": cutBatch(cutGone(a1), more, cutGone(c[0]), cutSwap(d[1], cutNumber(d[1]))),
		}
		return slices.Concat([]Entry{a1, a2, b1, b2}, c, d), sound, bad
	}
	node := func(m *cutMaker) ([]Entry, map[string][]Change, map[string][]Change) {
		// A has two leaves, and B two. A node holds 3.
		full := m.pairs(0)
		a1, a2 := m.entry(cutAt(2), 0, 50), m.entry(cutAt(3), 0, 30)
		c, d := m.pair(cutAt(8)), m.pair(cutAt(12))
		sound := map[string][]Change{
			"a removal after which P does not fit":   cutGone(a2),
			"a create":                               cutAdd(m.entry(cutAt(3), 1, 20)),
			"a replace of equal length":              cutSwap(a1, m.entry(cutAt(2), 0, 50)),
			"a replace of the number":                cutSwap(full[0], cutNumber(full[0])),
			"a removal that leaves nothing beside B": cutGone(full[0], full[1], a1, a2),
		}
		bad := map[string][]Change{
			"a removal after which P fits":  cutGone(a1, a2),
			"a removal among other changes": cutBatch(cutGone(a1, a2), cutSwap(full[0], cutNumber(full[0])), cutGone(c[0]), cutSwap(d[1], cutNumber(d[1]))),
		}
		return slices.Concat(full, []Entry{a1, a2}, m.pairs(4, 6), c, d), sound, bad
	}
	return []cutSide{
		{"a leaf beside a leaf", 0, 4, leaf},
		{"a node beside a node", 1, 3, node},
	}
}

// cutSorted gives the names of the cases in one order.
func cutSorted(cases map[string][]Change) []string {
	var names []string
	for name := range cases {
		names = append(names, name)
	}
	slices.Sort(names)
	return names
}

// TestSpliceLostBeside is test 25: B is lost, and only a change that makes P fit in
// one block needs it.
func TestSpliceLostBeside(t *testing.T) {
	p, right := cutPart(1, 0), cutPart(2, 1)
	for _, side := range cutSides() {
		for _, how := range cutLosses() {
			m := cutNewMaker()
			entries, sound, bad := side.make(m)
			setup := func(t *testing.T, name string) (*cutDir, fakeBlock, error) {
				t.Helper()
				hint := fmt.Sprintf("%s, %s, %s", side.name, how.name, name)
				w := cutNew(t, hint, limits{leaf: 100, node: side.node, group: 2}, m.h, entries)
				w.at(side.level, cutPart(2, 0))
				b := w.at(side.level, right)
				return w, b, w.lose(b, how)
			}
			for _, name := range cutSorted(sound) {
				t.Run(side.name+", "+how.name+", "+name, func(t *testing.T) {
					w, b, _ := setup(t, name)
					w.splice(sound[name])
					cutTimes(t, w, "B", b, 0)
				})
			}
			for _, name := range cutSorted(bad) {
				t.Run(side.name+", "+how.name+", "+name, func(t *testing.T) {
					w, b, cause := setup(t, name)
					w.lost(bad[name], true, []Range{p}, b, how, cause)
					cutTimes(t, w, "B", b, 1)
					rest := cutWithout(bad[name], cutWayRule{true, []Range{p}}.inWay)
					if len(rest) == 0 {
						return
					}
					w.splice(rest)
					cutTimes(t, w, "B", b, 0)
				})
			}
		}
	}
}

// judgeAsked holds that exactly these blocks were fetched, each once.
func (w *cutDir) judgeAsked(want ...fakeBlock) {
	w.t.Helper()
	asked := w.f.fetched()
	for _, b := range want {
		if n := asked[b.ref]; n != 1 {
			w.t.Errorf("%s: ADR 0066 §11: the block of level %d with %+v was fetched %d times, want once", w.hint, b.level, b.r, n)
		}
	}
	if n := w.asked(); n != len(want) {
		w.t.Errorf("%s: ADR 0066 §11: there were %d fetches, want %d", w.hint, n, len(want))
	}
}

// TestSpliceLostJoins has two joins in one batch, at one level. All lost blocks are
// in one error, and the others of the level are still fetched.
func TestSpliceLostJoins(t *testing.T) {
	lower, upper := cutPart(1, 0), cutPart(1, 1)
	cases := []struct {
		name   string
		lost   []int // of the leaves of the tree, from 0: 1 is beside 0, and 3 beside 2
		ranges []Range
	}{
		{"the lower one", []int{1}, []Range{lower}},
		{"the upper one", []int{3}, []Range{upper}},
		{"both", []int{1, 3}, []Range{lower, upper}},
	}
	for _, c := range cases {
		for i := range cutLosses() {
			how := func(n int) cutLoss { return cutLosses()[(i+n)%len(cutLosses())] }
			name := c.name + ", " + how(0).name
			t.Run(name, func(t *testing.T) {
				m := cutNewMaker()
				a, b := m.entry(cutAt(0), 0, 45), m.entry(cutAt(8), 0, 45)
				entries := []Entry{
					a, m.entry(cutAt(1), 0, 20), m.entry(cutAt(4), 0, 30), m.entry(cutAt(5), 0, 30),
					b, m.entry(cutAt(9), 0, 20), m.entry(cutAt(12), 0, 30), m.entry(cutAt(13), 0, 30),
				}
				w := cutNew(t, name, limits{leaf: 100, node: 4, group: 2}, m.h, entries)
				all := w.tree()
				var causes []error
				for n, leaf := range c.lost {
					causes = append(causes, w.lose(all[1+leaf], how(n)))
				}
				more := cutAdd(m.entry(cutAt(2), 0, 20))
				changes := cutBatch(cutGone(a, b), more)
				w.lost(changes, true, c.ranges, all[1+c.lost[0]], how(0), causes[0])
				w.judgeAsked(all...)
				w.splice(cutWithout(changes, cutWayRule{true, c.ranges}.inWay))
			})
		}
	}
}

// TestSpliceLostNested has two blocks beside a change, of which one is beside the
// range of the other. No range of the error is inside another one.
func TestSpliceLostNested(t *testing.T) {
	first, second, lower := cutPart(2, 0), cutPart(2, 1), cutPart(1, 0)
	third := cutPart(3, 3)
	cases := []struct {
		name   string
		lost   []Range
		ranges []Range
	}{
		{"the near one", []Range{third}, []Range{second}},
		{"the far one", []Range{first}, []Range{lower}},
		{"both", []Range{first, third}, []Range{lower}},
	}
	for _, c := range cases {
		for i := range cutLosses() {
			how := func(n int) cutLoss { return cutLosses()[(i+n)%len(cutLosses())] }
			name := c.name + ", " + how(0).name
			t.Run(name, func(t *testing.T) {
				m := cutNewMaker()
				gone := m.entry(cutAt(4), 0, 45)
				entries := append(m.pairs(8), gone, m.entry(cutAt(0), 0, 30), m.entry(cutAt(5), 0, 30), m.entry(cutAt(6), 0, 30))
				w := cutNew(t, name, limits{leaf: 100, node: 4, group: 2}, m.h, entries)
				var causes []error
				for n, r := range c.lost {
					causes = append(causes, w.lose(w.at(0, r), how(n)))
				}
				more := cutAdd(m.entry(cutAt(9), 0, 20))
				changes := cutBatch(cutGone(gone), more)
				w.lost(changes, true, c.ranges, w.at(0, c.lost[0]), how(0), causes[0])
				w.judgeAsked(w.tree()...)
				w.splice(cutWithout(changes, cutWayRule{true, c.ranges}.inWay))
			})
		}
	}
}

// TestSpliceLostOnWay is test 26: lost leaves on the way to changes, all in one error.
func TestSpliceLostOnWay(t *testing.T) {
	cases := []struct {
		name   string
		leaves []int
	}{
		{"one leaf", []int{5}},
		{"three leaves", []int{3, 7, 12}},
		{"three leaves side by side", []int{0, 1, 2}},
		{"more leaves than are fetched at once", []int{0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 15}},
	}
	for _, c := range cases {
		for i := range cutLosses() {
			how := func(n int) cutLoss { return cutLosses()[(i+n)%len(cutLosses())] }
			t.Run(c.name+", first "+how(0).name, func(t *testing.T) {
				w, _, changes := cutWide(t, c.name+", first "+how(0).name)
				all := w.tree()
				var ranges []Range
				var causes []error
				for n, leaf := range c.leaves {
					b := all[1+leaf]
					ranges = append(ranges, b.r)
					causes = append(causes, w.lose(b, how(n)))
				}
				w.lost(changes, false, ranges, all[1+c.leaves[0]], how(0), causes[0])
				w.judgeAsked(all...)
				w.splice(cutWithout(changes, cutWayRule{false, ranges}.inWay))
			})
		}
	}
}

// TestSpliceLostNodesOnWay has lost nodes. Their level is fetched whole, and no level
// below it.
func TestSpliceLostNodesOnWay(t *testing.T) {
	first, second, upper := cutPart(2, 0), cutPart(2, 1), cutPart(1, 1)
	cases := []struct {
		name  string
		level int
		lost  []Range
	}{
		{"the top node", 2, []Range{Whole()}},
		{"the first node", 1, []Range{first}},
		{"the last two nodes", 1, []Range{second, upper}},
	}
	for _, c := range cases {
		for i := range cutLosses() {
			how := func(n int) cutLoss { return cutLosses()[(i+n)%len(cutLosses())] }
			name := c.name + ", first " + how(0).name
			t.Run(name, func(t *testing.T) {
				m := cutNewMaker()
				entries := m.pairs(0, 2, 4, 6, 8, 12)
				w := cutNew(t, name, limits{leaf: 100, node: 3, group: 2}, m.h, entries)
				var changes []Change
				for _, e := range entries {
					changes = append(changes, cutSwap(e, cutNumber(e))...)
				}
				var causes []error
				for n, r := range c.lost {
					causes = append(causes, w.lose(w.at(c.level, r), how(n)))
				}
				w.lost(changes, false, c.lost, w.at(c.level, c.lost[0]), how(0), causes[0])
				want := slices.DeleteFunc(w.tree(), func(b fakeBlock) bool { return b.level < c.level })
				w.judgeAsked(want...)
				if rest := cutWithout(changes, cutWayRule{false, c.lost}.inWay); len(rest) > 0 {
					w.splice(rest)
				}
			})
		}
	}
}

// TestSpliceLostOnlyLeaf has a directory in the Leaf form whose one leaf is lost.
func TestSpliceLostOnlyLeaf(t *testing.T) {
	for _, how := range cutLosses() {
		t.Run(how.name, func(t *testing.T) {
			m := cutNewMaker()
			entries := m.pairs(4)
			w := cutNew(t, how.name, limits{leaf: 100, node: 4, group: 2}, m.h, entries)
			b := w.at(0, Whole())
			cause := w.lose(b, how)
			w.lost(cutGone(entries[0]), false, []Range{Whole()}, b, how, cause)
			w.judgeAsked(b)
		})
	}
}

// TestSpliceLostNewerBody has a Fetch that fails with an error that matches seal.ErrNewer
// and is no *MalformedError, as for a body with a block version that strata does not know. ADR
// 0067 §3 and §12: such a block is lost too, and the rest gets through.
func TestSpliceLostNewerBody(t *testing.T) {
	cases := []struct {
		name  string
		level int
		r     Range
	}{
		{"a leaf", 0, cutPart(3, 0)},
		{"a node", 1, cutPart(2, 0)},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			m := cutNewMaker()
			entries := m.pairs(0, 2, 4, 6, 8, 12)
			w := cutNew(t, c.name, limits{leaf: 100, node: 3, group: 2}, m.h, entries)
			b := w.at(c.level, c.r)
			err := &block.Error{Op: "fetch", Ref: b.ref, Err: fmt.Errorf("the body has %w", seal.ErrNewer)}
			w.f.fail(b.ref, err)

			// One change is below the lost block, and one is in the upper half.
			changes := cutBatch(cutSwap(entries[0], cutNumber(entries[0])), cutSwap(entries[8], cutNumber(entries[8])))
			w.lost(changes, false, []Range{b.r}, b, cutLoss{"newer body", seal.ErrNewer}, err)
			w.judgeAsked(slices.DeleteFunc(w.ways(changes), func(b fakeBlock) bool { return b.level < c.level })...)
			w.splice(cutWithout(changes, cutWayRule{false, []Range{b.r}}.inWay))
		})
	}
}

// TestSpliceLostWayFirst has a lost block on the way to a change, and one that would
// be joined. The ways are fetched first (§11, steps 2 and 4), so only they are named.
func TestSpliceLostWayFirst(t *testing.T) {
	for _, how := range cutLosses() {
		t.Run(how.name, func(t *testing.T) {
			m := cutNewMaker()
			gone := m.entry(cutAt(0), 0, 45)
			pair := m.pair(cutAt(8))
			entries := slices.Concat(m.pairs(12), pair, []Entry{gone, m.entry(cutAt(1), 0, 20), m.entry(cutAt(4), 0, 30), m.entry(cutAt(5), 0, 30)})
			w := cutNew(t, how.name, limits{leaf: 100, node: 4, group: 2}, m.h, entries)
			beside, way := w.at(0, cutPart(2, 1)), w.at(0, cutPart(2, 2))
			atBeside := w.lose(beside, how)
			atWay := w.lose(way, how)
			swap := cutSwap(pair[0], cutNumber(pair[0]))
			changes := cutBatch(cutGone(gone), swap)
			w.lost(changes, false, []Range{way.r}, way, how, atWay)
			cutTimes(t, w, "the block that would be joined", beside, 0)
			// The second try leaves out the change in the way, and meets the other one.
			w.lost(cutGone(gone), true, []Range{cutPart(1, 0)}, beside, how, atBeside)
		})
	}
}

// TestSpliceLostBeforeConflict has a lost leaf on the way to one change, and a wrong
// Old in another leaf. All ways are fetched before any Old is compared (§11, step 2).
func TestSpliceLostBeforeConflict(t *testing.T) {
	cases := []struct {
		name  string
		lost  int
		wrong int
	}{
		{"the wrong Old is after the lost leaf", 3, 15},
		{"the wrong Old is before the lost leaf", 12, 0},
	}
	for _, c := range cases {
		for _, how := range cutLosses() {
			name := c.name + ", " + how.name
			t.Run(name, func(t *testing.T) {
				w, _, changes := cutWide(t, name)
				changes[c.wrong].Old.Number += 5
				all := w.tree()
				b := all[1+c.lost]
				cause := w.lose(b, how)
				w.lost(changes, false, []Range{b.r}, b, how, cause)
				w.judgeAsked(all...)
				// Without the lost leaf, the wrong Old is what remains.
				rest := cutWithout(changes, cutWayRule{false, []Range{b.r}}.inWay)
				if err := w.refused(rest); !errors.Is(err, ErrConflict) {
					t.Errorf("ADR 0066 §11: Splice = %v, want ErrConflict", err)
				}
			})
		}
	}
}

// TestSpliceLostTwoLevels has a lost node for one join, and a lost leaf for a join in
// the other half. The highest level goes first (§11), so the first error has only the
// range of the node, and the leaf is not asked for.
func TestSpliceLostTwoLevels(t *testing.T) {
	lower, upper := cutPart(1, 0), cutPart(1, 1)
	for i := range cutLosses() {
		how := func(n int) cutLoss { return cutLosses()[(i+n)%len(cutLosses())] }
		name := "the node is " + how(0).name
		t.Run(name, func(t *testing.T) {
			m := cutNewMaker()
			// In the lower half, two nodes of two leaves, where a node holds 3. In the
			// upper half, two leaves of 65 and 60 bytes, where a leaf holds 100.
			one, two := m.entry(cutAt(2), 0, 50), m.entry(cutAt(3), 0, 30)
			big := m.entry(cutAt(8), 0, 45)
			entries := append(m.pairs(0, 4, 6), one, two, big, m.entry(cutAt(9), 0, 20), m.entry(cutAt(12), 0, 30), m.entry(cutAt(13), 0, 30))
			w := cutNew(t, name, limits{leaf: 100, node: 3, group: 2}, m.h, entries)
			node, leaf := w.at(1, cutPart(2, 1)), w.at(0, cutPart(2, 3))
			atNode, atLeaf := w.lose(node, how(0)), w.lose(leaf, how(1))

			changes := cutBatch(cutGone(one, two, big), cutAdd(m.entry(cutAt(10), 0, 20)))
			w.lost(changes, true, []Range{lower}, node, how(0), atNode)
			w.judgeAsked(append(w.ways(changes), node)...)

			changes = cutWithout(changes, cutWayRule{true, []Range{lower}}.inWay)
			w.lost(changes, true, []Range{upper}, leaf, how(1), atLeaf)
			w.judgeAsked(append(w.ways(changes), leaf)...)

			w.splice(cutWithout(changes, cutWayRule{true, []Range{upper}}.inWay))
		})
	}
}

// TestSpliceLostWaysTwoLevels has a lost node, and a lost leaf below another node, both
// on the way to a create. A third create is in a sound leaf. Each call names one level.
func TestSpliceLostWaysTwoLevels(t *testing.T) {
	first, third := cutPart(2, 0), cutPart(3, 2)
	for i := range cutLosses() {
		how := func(n int) cutLoss { return cutLosses()[(i+n)%len(cutLosses())] }
		name := "the node is " + how(0).name
		t.Run(name, func(t *testing.T) {
			m := cutNewMaker()
			entries := m.pairs(0, 6, 12)
			var changes []Change
			for _, p := range []uint64{2, 4, 8} {
				// A leaf of 80 bytes, and a create of 20.
				entries = append(entries, m.entry(cutAt(p), 0, 50), m.entry(cutAt(p+1), 0, 30))
				changes = append(changes, cutAdd(m.entry(cutAt(p), 1, 20))...)
			}
			w := cutNew(t, name, limits{leaf: 100, node: 3, group: 2}, m.h, entries)
			node, leaf := w.at(1, first), w.at(0, third)
			atNode, atLeaf := w.lose(node, how(0)), w.lose(leaf, how(1))

			w.lost(changes, false, []Range{first}, node, how(0), atNode)
			w.judgeAsked(slices.DeleteFunc(w.ways(changes), func(b fakeBlock) bool { return b.level == 0 })...)

			changes = cutWithout(changes, cutWayRule{false, []Range{first}}.inWay)
			w.lost(changes, false, []Range{third}, leaf, how(1), atLeaf)
			w.judgeAsked(w.ways(changes)...)

			changes = cutWithout(changes, cutWayRule{false, []Range{third}}.inWay)
			if len(changes) != 1 {
				t.Fatalf("the case has %d changes left, want 1", len(changes))
			}
			w.splice(changes)
		})
	}
}

// TestSpliceLostNestedStart has two joins whose longer ranges both start at 0, one
// inside the other. Only the longer one is in the error, and Err is that of the lost
// block with the lowest range, which is the near one here.
func TestSpliceLostNestedStart(t *testing.T) {
	lower := cutPart(1, 0)
	far := cutPart(2, 1)
	cases := []struct {
		name   string
		change uint64 // the place of the leaf with the change
		still  uint64 // the place of the leaf beside it
		near   Range  // the range of that leaf
	}{
		{"the near block is after the change", 0, 2, cutPart(3, 1)},
		{"the near block is before the change", 2, 0, cutPart(3, 0)},
	}
	for _, c := range cases {
		for i := range cutLosses() {
			how := func(n int) cutLoss { return cutLosses()[(i+n)%len(cutLosses())] }
			name := c.name + ", " + how(0).name
			t.Run(name, func(t *testing.T) {
				m := cutNewMaker()
				gone := m.entry(cutAt(c.change), 0, 45)
				entries := append(m.pairs(8), gone, m.entry(cutAt(c.change+1), 0, 30), m.entry(cutAt(c.still), 0, 30), m.entry(cutAt(4), 0, 30))
				w := cutNew(t, name, limits{leaf: 100, node: 4, group: 2}, m.h, entries)
				near := w.at(0, c.near)
				atNear := w.lose(near, how(0))
				w.lose(w.at(0, far), how(1))
				changes := cutBatch(cutGone(gone), cutAdd(m.entry(cutAt(9), 0, 20)))
				w.lost(changes, true, []Range{lower}, near, how(0), atNear)
				w.judgeAsked(w.tree()...)
				w.splice(cutWithout(changes, cutWayRule{true, []Range{lower}}.inWay))
			})
		}
	}
}

// TestSpliceLostHidden has a node a with one child, which hides what a longer range
// around it needs (§11). A node holds 4 children.
//
// Before, there are four nodes of level 1: a in the first eighth, with one leaf; b in
// the second eighth, with 4; Y in the second quarter, with 2; and one in the upper half.
// The batch leaves one leaf of b. So the first quarter fits in one node and needs a. The
// lower half fits too and needs Y, but it is only a longer range around the first
// quarter. So a is asked for first, and Y after it.
//
// With nothing lost, the whole call needs the ways, a and Y, in this order. If the leaf
// of a is small, it is joined with that of b, and is needed after Y.
func TestSpliceLostHidden(t *testing.T) {
	quarter, lower := cutPart(2, 0), cutPart(1, 0)
	for _, small := range []bool{false, true} {
		setup := func(t *testing.T, name string) (w *cutDir, a, y, leaf fakeBlock, changes []Change) {
			t.Helper()
			m := cutNewMaker()
			entries := m.pair(cutFine(0))
			if small {
				entries = []Entry{m.entry(cutFine(0), 0, 30)}
			}
			var gone []Entry
			for _, p := range []uint64{8, 10, 12, 14} {
				gone = append(gone, m.pair(cutFine(p))...)
			}
			other := m.pairs(8, 12)
			entries = slices.Concat(entries, gone, m.pairs(4, 6), other)
			w = cutNew(t, name, limits{leaf: 100, node: 4, group: 2}, m.h, entries)
			a, y, leaf = w.at(1, cutPart(3, 0)), w.at(1, cutPart(2, 1)), w.at(0, cutPart(3, 0))
			b := w.at(1, cutPart(3, 1))
			if len(a.children) != 1 || len(b.children) != 4 || len(y.children) != 2 {
				t.Fatalf("the case has nodes with %d, %d and %d children, want 1, 4 and 2", len(a.children), len(b.children), len(y.children))
			}
			changes = cutBatch(cutGone(gone[1:]...), cutSwap(other[0], cutNumber(other[0])))
			return w, a, y, leaf, changes
		}
		size := fmt.Sprintf("small leaf %v, ", small)
		t.Run(size+"nothing is lost", func(t *testing.T) {
			w, a, y, leaf, changes := setup(t, size+"nothing is lost")
			ways := len(w.ways(changes))
			want := []block.Ref{a.ref, y.ref}
			if small {
				want = append(want, leaf.ref)
			}
			var mu sync.Mutex
			var order []block.Ref
			w.f.onFetch(func(_ context.Context, r block.Ref) {
				mu.Lock()
				defer mu.Unlock()
				order = append(order, r)
			})
			w.splice(changes)
			if len(order) < ways || !slices.Equal(order[ways:], want) {
				t.Errorf("ADR 0066 §11: the fetches are %v, want %d on the ways and then %v", order, ways, want)
			}
		})
		for i := range cutLosses() {
			how := func(n int) cutLoss { return cutLosses()[(i+n)%len(cutLosses())] }
			name := size + "a and Y are lost, a is " + how(0).name
			t.Run(name, func(t *testing.T) {
				w, a, y, _, changes := setup(t, name)
				cause := w.lose(a, how(0))
				w.lose(y, how(1))
				w.lost(changes, true, []Range{quarter}, a, how(0), cause)
				w.judgeAsked(append(w.ways(changes), a)...)
				w.splice(cutWithout(changes, cutWayRule{true, []Range{quarter}}.inWay))
			})
			name = size + "only Y is lost, and is " + how(0).name
			t.Run(name, func(t *testing.T) {
				w, a, y, _, changes := setup(t, name)
				cause := w.lose(y, how(0))
				w.lost(changes, true, []Range{lower}, y, how(0), cause)
				w.judgeAsked(append(w.ways(changes), a, y)...)
				w.splice(cutWithout(changes, cutWayRule{true, []Range{lower}}.inWay))
			})
		}
	}
}

// cutFalse is an old tree in which the sums of one node are false. build makes only
// sound trees, so the test makes the blocks itself.
type cutFalse struct {
	old   Root
	entry Entry       // the one that goes, or gets another number
	way   []block.Ref // the blocks on the way to it
	above []block.Ref // sound nodes that lead from the top to the false one
	bad   block.Ref   // the false node
}

// cutFalseTree makes the blocks of a cutFalse. A leaf holds 200 bytes.
type cutFalseTree struct {
	t *testing.T
	f *fakeBlocks
	l limits
}

// node stores a node, and returns its Ref.
func (b cutFalseTree) node(level int, r Range, children ...Child) block.Ref {
	b.t.Helper()
	p, err := encodeNode(level, r, r == Whole(), children, b.l)
	return cutStore(b.t, b.f, seal.KindIndirect, p, err)
}

// sound stores a leaf with the entries, and above it nodes with one child up to the
// level. It returns the child for the top node, and the Refs of the blocks.
func (b cutFalseTree) sound(level int, r Range, entries ...Entry) (Child, []block.Ref) {
	b.t.Helper()
	p, err := encodeLeaf(r, entries, b.l)
	refs := []block.Ref{cutStore(b.t, b.f, seal.KindDirent, p, err)}
	c := Child{Name: refs[0].Name, Range: r, Sum: Sum{Count: uint32(len(entries))}}
	for _, e := range entries {
		c.Sum.Bytes += uint64(e.Size())
	}
	for i := 1; i <= level; i++ {
		ref := b.node(i, r, c)
		refs = append(refs, ref)
		c.Name, c.Sum.Nodes = ref.Name, 1
	}
	return c, refs
}

// TestSpliceFalseSums is the part of test 25 on false sums that would reach the root. A
// new tree with nodes has at most 200 bytes, which one leaf holds, so sums are false.
// Splice finds the fault, and never returns that root (§11). While the tree has more
// bytes, it does not ask for the false node.
func TestSpliceFalseSums(t *testing.T) {
	// Each false node has two children of 110 bytes, which is more than its parent says.
	cases := []struct {
		name string
		node int
		make func(b cutFalseTree, m *cutMaker) cutFalse
	}{
		{"the false node is the only one left", 2, func(b cutFalseTree, m *cutMaker) cutFalse {
			e := m.entry(cutAt(0), 0, 20)
			low, way := b.sound(1, cutPart(1, 0), e)
			c2 := b.node(1, cutPart(1, 1),
				rulesC(0x51, cutPart(2, 2).Start, 54, 0, 110, 4),
				rulesC(0x52, cutPart(2, 3).Start, 54, 0, 110, 4))
			top := b.node(2, Whole(), low,
				Child{Name: c2.Name, Range: cutPart(1, 1), Sum: Sum{Nodes: 2, Bytes: 190, Count: 8}})
			return cutFalse{Root{Size: 210, Count: 9, Depth: 2, Name: top.Name}, e, append(way, top), nil, c2}
		}},
		{"the removal is outside the doubled range", 3, func(b cutFalseTree, m *cutMaker) cutFalse {
			e := m.entry(cutAt(8), 0, 30)
			high, way := b.sound(1, cutPart(1, 1), e, m.entry(cutAt(9), 0, 30), m.entry(cutAt(10), 0, 30))
			bad := b.node(1, cutPart(2, 0),
				rulesC(0x51, cutPart(3, 0).Start, 53, 0, 110, 2),
				rulesC(0x52, cutPart(3, 1).Start, 53, 0, 110, 2))
			top := b.node(2, Whole(),
				Child{Name: bad.Name, Range: cutPart(2, 0), Sum: Sum{Nodes: 3, Bytes: 100, Count: 5}},
				rulesC(0x53, cutPart(2, 1).Start, 54, 1, 20, 1), // E, which has no block
				high)
			return cutFalse{Root{Size: 210, Count: 9, Depth: 2, Name: top.Name}, e, append(way, top), nil, bad}
		}},
		{"the false node is below a sound one", 2, func(b cutFalseTree, m *cutMaker) cutFalse {
			e := m.entry(cutAt(0), 0, 20)
			low, way := b.sound(2, cutPart(1, 0), e)
			d1 := b.node(1, cutPart(2, 2),
				rulesC(0x51, cutPart(3, 4).Start, 53, 0, 110, 2),
				rulesC(0x52, cutPart(3, 5).Start, 53, 0, 110, 2))
			c2 := b.node(2, cutPart(1, 1),
				Child{Name: d1.Name, Range: cutPart(2, 2), Sum: Sum{Nodes: 2, Bytes: 95, Count: 4}},
				rulesC(0x53, cutPart(2, 3).Start, 54, 2, 95, 4)) // D2, which has no block
			top := b.node(3, Whole(), low,
				Child{Name: c2.Name, Range: cutPart(1, 1), Sum: Sum{Nodes: 2, Bytes: 190, Count: 8}})
			return cutFalse{Root{Size: 210, Count: 9, Depth: 3, Name: top.Name}, e, append(way, top), []block.Ref{c2}, d1}
		}},
	}
	for _, c := range cases {
		setup := func(t *testing.T) (*fakeBlocks, *Dirs, cutFalse) {
			t.Helper()
			f, m := newFakeBlocks(), cutNewMaker()
			l := limits{leaf: 200, node: c.node, group: 2}
			tree := c.make(cutFalseTree{t, f, l}, m)
			// The rules of §9 for a root in the Tree form.
			old := tree.old
			size, count := old.Size, uint64(old.Count)
			if size <= uint64(l.leaf) || size < 19*count || size > 273*count || old.Depth < 1 || old.Depth > 3 || old.Name == (seal.Name{}) {
				t.Fatalf("the case has an old root that breaks a rule of ADR 0066 §9: %s", cutShow(old))
			}
			d, err := newDirs(f, m.h, l)
			if err != nil {
				t.Fatalf("newDirs = %v, want no error", err)
			}
			f.reset()
			return f, d, tree
		}
		judge := func(t *testing.T, f *fakeBlocks, want []block.Ref) {
			t.Helper()
			asked := f.fetched()
			for _, ref := range want {
				if asked[ref] != 1 {
					t.Errorf("ADR 0066 §11: %v was fetched %d times, want once", ref, asked[ref])
				}
			}
			for ref, n := range asked {
				if n > 0 && !slices.Contains(want, ref) {
					t.Errorf("ADR 0066 §11: %v was fetched %d times, want never", ref, n)
				}
			}
		}
		t.Run(c.name+", a removal", func(t *testing.T) {
			f, d, tree := setup(t)
			root, list, err := d.Splice(context.Background(), tree.old, cutGone(tree.entry))
			var lost *LostError
			if !errors.As(err, &lost) {
				t.Fatalf("ADR 0066 §11: Splice = %v with the root %s, want a *LostError", err, cutShow(root))
			}
			if !lost.Join || !slices.Equal(lost.Ranges, []Range{Whole()}) {
				t.Errorf("ADR 0066 §11: Join %v with %+v, want true with only Ω", lost.Join, lost.Ranges)
			}
			var bad *MalformedError
			if !errors.As(lost.Err, &bad) {
				t.Fatalf("ADR 0066 §11: Err is %v, want a *MalformedError", lost.Err)
			}
			if bad.Rule != RuleChild || bad.Ref != tree.bad {
				t.Errorf("ADR 0066 §9: Err is %v of %v, want %v of the false node %v", bad.Rule, bad.Ref, RuleChild, tree.bad)
			}
			if root != (Root{}) || len(list) != 0 {
				t.Errorf("ADR 0066 §11: after the error there are %d blocks and the root %s, want none and the zero Root", len(list), cutShow(root))
			}
			judge(t, f, slices.Concat(tree.way, tree.above, []block.Ref{tree.bad}))
		})
		t.Run(c.name+", a replace of equal length", func(t *testing.T) {
			f, d, tree := setup(t)
			root, list, err := d.Splice(context.Background(), tree.old, cutSwap(tree.entry, cutNumber(tree.entry)))
			if err != nil {
				t.Fatalf("ADR 0066 §11: Splice = %v, want no error", err)
			}
			want := tree.old
			want.Name = root.Name
			if root != want || root.Name == tree.old.Name {
				t.Errorf("ADR 0066 §2: the root is %s, want that of before with another name: %s", cutShow(root), cutShow(tree.old))
			}
			if len(list) != len(tree.way) {
				t.Errorf("ADR 0066 §11: the list has %d blocks, want the %d on the way", len(list), len(tree.way))
			}
			judge(t, f, tree.way)
		})
	}
}

// TestSpliceFalseSumsInline is the part of test 25 on false sums with at most 96 bytes
// left. Splice then asks for every unread block of the new tree, so the need is one as
// for any other block (§11, "Another need can come first"). Ranges is the doubled range
// of the false node B, and a change in it shrinks.
func TestSpliceFalseSumsInline(t *testing.T) {
	f, m := newFakeBlocks(), cutNewMaker()
	l := limits{leaf: 100, node: 5, group: 2}
	b := cutFalseTree{t, f, l}
	var entries []Entry
	var leaves []Child
	var want []block.Ref
	for p := uint64(4); p < 8; p++ {
		two := []Entry{m.entry(cutAt(p), 0, 40), m.entry(cutAt(p), 1, 40)}
		plaintext, err := encodeLeaf(cutPart(4, p), two, l)
		ref := cutStore(t, f, seal.KindDirent, plaintext, err)
		entries = append(entries, two...)
		leaves = append(leaves, Child{Name: ref.Name, Range: cutPart(4, p), Sum: Sum{Bytes: 80, Count: 2}})
		want = append(want, ref)
	}
	// The parent says 40 bytes of B, and its children have 120.
	bad := b.node(1, cutPart(2, 0),
		rulesC(0x51, cutPart(3, 0).Start, 53, 0, 60, 1),
		rulesC(0x52, cutPart(3, 1).Start, 53, 0, 60, 1))
	sound := b.node(1, cutPart(2, 1), leaves...)
	top := b.node(2, Whole(),
		Child{Name: bad.Name, Range: cutPart(2, 0), Sum: Sum{Nodes: 2, Bytes: 40, Count: 2}},
		Child{Name: sound.Name, Range: cutPart(2, 1), Sum: Sum{Nodes: 4, Bytes: 320, Count: 8}})
	want = append(want, top, sound, bad)
	old := Root{Size: 360, Count: 10, Depth: 2, Name: top.Name}
	if err := checkRoot(old, l); err != nil {
		t.Fatalf("the case has an old root that breaks a rule of ADR 0066 §9: %v", err)
	}
	d, err := newDirs(f, m.h, l)
	if err != nil {
		t.Fatalf("newDirs = %v, want no error", err)
	}

	changes := cutGone(entries...)
	root, list, err := d.Splice(context.Background(), old, changes)
	var lost *LostError
	if !errors.As(err, &lost) {
		t.Fatalf("ADR 0066 §11: Splice = %v with the root %s, want a *LostError", err, cutShow(root))
	}
	if !lost.Join || !slices.Equal(lost.Ranges, []Range{cutPart(1, 0)}) {
		t.Errorf("ADR 0066 §11: Join %v with %+v, want true with only the lower half", lost.Join, lost.Ranges)
	}
	if !fakeMalformed(lost.Err, bad, RuleChild) {
		t.Errorf("ADR 0066 §9: Err is %v, want %v of the false node %v", lost.Err, RuleChild, bad)
	}
	if !slices.ContainsFunc(changes, cutWayRule{true, lost.Ranges}.inWay) {
		t.Errorf("ADR 0066 §8: no change in %+v shrinks, so the point cannot go on", lost.Ranges)
	}
	if root != (Root{}) || len(list) != 0 {
		t.Errorf("ADR 0066 §11: after the error there are %d blocks and the root %s, want none and the zero Root", len(list), cutShow(root))
	}
	asked := f.fetched()
	for _, ref := range want {
		if asked[ref] != 1 {
			t.Errorf("ADR 0066 §11: %v was fetched %d times, want once", ref, asked[ref])
		}
	}
	if len(asked) != len(want) {
		t.Errorf("ADR 0066 §11: %d blocks were fetched, want %d", len(asked), len(want))
	}
}

// TestSpliceOtherFailure has a failure that does not say that a block is lost. It
// passes by ==, also if another block of the level is lost.
func TestSpliceOtherFailure(t *testing.T) {
	failures := []struct {
		name string
		err  error
	}{
		{"the store is down", errors.New("the store is down")},
		{"the layer is closed", fmt.Errorf("a fetch: %w", block.ErrClosed)},
		{"the ctx ended", context.Canceled},
	}
	places := []struct {
		name  string
		lost  []int
		fails int
	}{
		{"nothing is lost", nil, 6},
		{"a block before it is lost", []int{0}, 15},
		{"a block after it is lost", []int{15}, 0},
		{"blocks on both sides are lost", []int{4, 6}, 5},
	}
	for _, failure := range failures {
		for _, place := range places {
			for _, how := range cutLosses() {
				name := failure.name + ", " + place.name + ", " + how.name
				t.Run(name, func(t *testing.T) {
					w, _, changes := cutWide(t, name)
					all := w.tree()
					for _, leaf := range place.lost {
						w.lose(all[1+leaf], how)
					}
					w.f.fail(all[1+place.fails].ref, failure.err)
					if err := w.refused(changes); err != failure.err {
						t.Errorf("ADR 0066 §11: Splice = %v, want %v itself", err, failure.err)
					}
				})
			}
		}
	}
}

// TestSpliceOtherFailureBeside has such a failure in a block that would be joined.
func TestSpliceOtherFailureBeside(t *testing.T) {
	for _, side := range cutSides() {
		t.Run(side.name, func(t *testing.T) {
			m := cutNewMaker()
			entries, _, bad := side.make(m)
			w := cutNew(t, side.name, limits{leaf: 100, node: side.node, group: 2}, m.h, entries)
			down := errors.New("the store is down")
			w.f.fail(w.at(side.level, cutPart(2, 1)).ref, down)
			if err := w.refused(bad["a removal after which P fits"]); err != down {
				t.Errorf("ADR 0066 §11: Splice = %v, want the error of Fetch itself", err)
			}
		})
	}
}

// judgeLost compares a *LostError with the table of §11. gone are the lost blocks, old
// is the old tree, and root and next are the new one.
func (w *cutDir) judgeLost(e *LostError, gone map[block.Ref]bool, old []fakeBlock, root Root, next []fakeBlock, changes []Change) {
	w.t.Helper()
	// The lost blocks on the ways, of the highest level that has one.
	var ways []Range
	level := -1
	var beside []Range
	for _, b := range old {
		row := cutRow(b, root, next, changes)
		switch {
		case !gone[b.ref] || !cutFetched[row]:
		case row == cutOnWay && b.level > level:
			level, ways = b.level, []Range{b.r}
		case row == cutOnWay && b.level == level:
			ways = append(ways, b.r)
		case row != cutOnWay:
			bits := b.r.Bits + 1
			beside = append(beside, Range{Start: b.r.Start >> bits << bits, Bits: bits})
		}
	}
	if len(ways) > 0 {
		if e.Join || !slices.Equal(e.Ranges, ways) {
			w.t.Fatalf("%s: ADR 0066 §11: Join %v with %+v, want the ways %+v", w.hint, e.Join, e.Ranges, ways)
		}
		return
	}
	if !e.Join || len(e.Ranges) == 0 {
		w.t.Fatalf("%s: ADR 0066 §11: Join %v with %+v, want some of the joins %+v", w.hint, e.Join, e.Ranges, beside)
	}
	for i, r := range e.Ranges {
		if !slices.Contains(beside, r) {
			w.t.Fatalf("%s: ADR 0066 §11: the range %+v is not twice that of a lost block that is needed: %+v", w.hint, r, beside)
		}
		if i == 0 {
			continue
		}
		last := e.Ranges[i-1]
		if r.Start <= last.Start || cutHolds(last, r.Start) || cutHolds(r, last.Start) {
			w.t.Fatalf("%s: ADR 0066 §11: the ranges %+v do not ascend, or one is inside another", w.hint, e.Ranges)
		}
	}
}

// TestSpliceLostRandom loses blocks of random trees, and leaves out what §8 says until
// the rest gets through.
func TestSpliceLostRandom(t *testing.T) {
	const seeds = 1500
	losses := cutLosses()
	ways, joins, untouched, most := 0, 0, 0, 0
	for seed := uint64(1); seed <= seeds; seed++ {
		g := cutNewRandom(seed)
		var entries []Entry
		for _, cookie := range g.slots {
			if g.IntN(3) > 0 {
				entries = append(entries, g.entry(cookie))
			}
		}
		if cutTooDeep(entries, g.l) {
			continue
		}
		w := cutNew(t, fmt.Sprintf("seed %d", seed), g.l, g.m.h, entries)
		old := w.tree()
		changes := g.batch(w)
		if len(old) == 0 || len(changes) == 0 {
			continue
		}
		gone := map[block.Ref]bool{}
		for range 1 + g.IntN(3) {
			b := old[g.IntN(len(old))]
			if !gone[b.ref] {
				gone[b.ref] = true
				w.lose(b, losses[g.IntN(len(losses))])
			}
		}
		for try := 1; len(changes) > 0; try++ {
			w.hint = fmt.Sprintf("seed %d, node limit %d, try %d", seed, g.l.node, try)
			if try > 8 {
				t.Fatalf("%s: ADR 0066 §8: the rest does not get through after 8 tries", w.hint)
			}
			most = max(most, try)
			after := cutApply(w.entries, changes)
			deep := cutTooDeep(after, w.l)
			var root Root
			var next []fakeBlock
			needs := false
			if !deep {
				made, blocks := build(after, w.l)
				root, next = made, blocksOf(t, made, blocks, w.l)
				for _, b := range old {
					needs = needs || gone[b.ref] && cutFetched[cutRow(b, root, next, changes)]
				}
				if !needs {
					w.splice(changes)
					if try == 1 {
						untouched++
					}
					break
				}
			}
			err := w.refused(changes)
			var lost *LostError
			var rest []Change
			switch {
			case errors.As(err, &lost):
				if !deep {
					w.judgeLost(lost, gone, old, root, next, changes)
				}
				if lost.Join {
					joins++
				} else {
					ways++
				}
				rest = cutWithout(changes, cutWayRule{lost.Join, lost.Ranges}.inWay)
			case deep && errors.Is(err, ErrTooDeep):
				rest = cutWithout(changes, Change.Grows)
			default:
				t.Fatalf("%s: ADR 0066 §11: Splice = %v, want a *LostError, or ErrTooDeep for a tree that is too deep (%v)", w.hint, err, deep)
			}
			if len(rest) == len(changes) {
				t.Fatalf("%s: ADR 0066 §8: %v is in the way of no change", w.hint, err)
			}
			changes = rest
		}
	}
	t.Logf("%d errors on a way, %d for a join, %d batches that needed no lost block, at most %d tries", ways, joins, untouched, most)
	if ways == 0 || joins == 0 || untouched == 0 {
		t.Error("the random cases do not have each kind, so the test shows too little")
	}
}
