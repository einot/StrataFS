// Spec: docs/adr/0068-a-call-that-must-be-durable-waits-for-a-consistency-point-that-it-shares.md §3, §8, §13

package change

import (
	"iter"
	"math"
	"math/bits"

	"strata/internal/dir"
)

const (
	// hashShift is the bits of a cookie below its hash (ADR 0066 §1).
	hashShift = 7

	// splitCharge is the charge of one split that the names of a set add.
	splitCharge = 3072
)

// names is what one set changes in one directory, by cookie. It is a binary tree
// over the bits of the cookie with a branch only where two cookies differ, so no
// path is longer than 64 steps whatever the number of names. The zero value is
// empty. Any number of readers can use it while nobody changes it.
//
// It also keeps the net of the splits (dir.Splits) by range. Each range of hashes
// that holds a kept name belongs to one node: the highest whose cookies all lie in
// the range. So the nets need no nodes of their own, and that of a range goes with
// the last name in it.
type names struct {
	root *nameNode
	n    int
	kept int64 // the charge of the names, without the splits
}

// nameNode is a leaf if free is 0, and an inner node with two children if not.
type nameNode struct {
	key    uint64       // the cookie of a leaf; the bits that all cookies below share, the rest zero
	free   uint8        // the low bits in which the cookies below can differ, 0 to 64
	child  [2]*nameNode // nil in a leaf
	change *dir.Change  // nil in an inner node
	splits dir.Splits   // the net of each range that belongs to this node
	sums   dir.Sums     // of all names and splits at and below this node
}

// mask covers the bits that are free below n.
func (n *nameNode) mask() uint64 {
	return uint64(1)<<n.free - 1
}

// side is the child of the inner node n under which cookie belongs.
func (n *nameNode) side(cookie uint64) uint64 {
	return cookie >> (n.free - 1) & 1
}

// rangesFrom has the bits of a dir.Splits for the ranges that hold every cookie of
// a node with this many free bits. Those that the node above has too are its own.
func rangesFrom(free uint8) uint64 {
	if free <= hashShift {
		return math.MaxUint64
	}
	return uint64(math.MaxUint64) << (free - hashShift)
}

// netOf is the number of the given ranges that are split now, less those that were.
func netOf(s *dir.Splits, level int, ranges uint64) int64 {
	made, undone := s.Made[level]&ranges, s.Undone[level]&ranges
	return int64(bits.OnesCount64(made) - bits.OnesCount64(undone))
}

// nameCharge is the charge of one kept name (§8).
func nameCharge(c *dir.Change) int64 {
	return int64(kib + len(c.Old.Name) + len(c.New.Name) + c.New.Size())
}

func (t *names) len() int {
	return t.n
}

// charge is that of all kept names and of the splits that they add.
func (t *names) charge() int64 {
	if t.root == nil {
		return 0
	}
	splits := int64(0)
	for _, net := range t.root.sums.Splits {
		splits += net
	}
	return t.kept + splitCharge*max(splits, 0)
}

// find returns the kept change of cookie, or nil.
func (t *names) find(cookie uint64) *dir.Change {
	n := t.root
	for n != nil && n.free != 0 {
		n = n.child[n.side(cookie)]
	}
	// The way down does not look at the skipped bits, so the leaf decides.
	if n == nil || n.key != cookie {
		return nil
	}
	return n.change
}

func (t *names) get(cookie uint64) (dir.Change, bool) {
	c := t.find(cookie)
	if c == nil {
		return dir.Change{}, false
	}
	return *c, true
}

// ascend gives the changes of the cookies above after, in ascending order. Nobody
// may change t while it runs.
func (t *names) ascend(after uint64) iter.Seq[dir.Change] {
	return func(yield func(dir.Change) bool) {
		t.root.walk(after, yield)
	}
}

// walk reports false when the loop has stopped. It does not enter a subtree that
// has no cookie above after.
func (n *nameNode) walk(after uint64, yield func(dir.Change) bool) bool {
	if n == nil || n.key|n.mask() <= after {
		return true
	}
	if n.free == 0 {
		return yield(*n.change)
	}
	return n.child[0].walk(after, yield) && n.child[1].walk(after, yield)
}

// sums is what the kept names add to r, which must be a sound range. It takes one
// way down.
func (t *names) sums(r dir.Range) dir.Sums {
	free := r.Bits + hashShift
	mask := uint64(1)<<free - 1
	first := r.Start << hashShift
	n := t.root
	for n != nil && n.free > free && first&^n.mask() == n.key {
		n = n.child[n.side(first)]
	}
	if n == nil || n.free > free || n.key&^mask != first {
		return dir.Sums{}
	}
	// All names of r are below n, but n can also have the nets of longer ranges.
	sums := n.sums
	for level := range sums.Splits {
		sums.Splits[level] -= netOf(&n.splits, level, rangesFrom(free+1))
	}
	return sums
}

// apply puts the changes of a step over what is there. step ascends by cookie, and
// splits has one element for each, from dir.Missing. Old of each change is the New
// that is kept for its cookie.
//
// A range that holds several changes of the step is only in the splits of the first
// one, which can be a name that is not kept in the end. So all cookies go in first,
// and those that change nothing go out last.
func (t *names) apply(step []dir.Change, splits []dir.Splits) {
	for _, c := range step {
		if have := t.find(c.Cookie); have != nil {
			c.Old = have.Old
		}
		t.root = t.putBelow(t.root, &c)
	}
	for i, s := range splits {
		t.addSplits(step[i].Cookie, s)
	}
	for _, c := range step {
		t.dropEqual(c.Cookie)
	}
}

// putUnder puts the changes of a sealed set under those of t. below is not used
// again.
func (t *names) putUnder(below *names) {
	if t.root == nil {
		*t = *below
		return
	}
	below.root.each(func(n *nameNode) {
		if n.change == nil {
			return
		}
		c := n.change
		if have := t.find(c.Cookie); have != nil {
			c = &dir.Change{Cookie: c.Cookie, Old: c.Old, New: have.New}
		}
		t.root = t.putBelow(t.root, c)
	})
	// t now has every cookie of below, so it has a node for each range with a net.
	below.root.each(func(n *nameNode) {
		t.addSplits(n.key, n.splits)
	})
	below.root.each(func(n *nameNode) {
		if n.change != nil {
			t.dropEqual(n.key)
		}
	})
}

// each calls f for n and every node below it.
func (n *nameNode) each(f func(*nameNode)) {
	if n == nil {
		return
	}
	f(n)
	n.child[0].each(f)
	n.child[1].each(f)
}

// putBelow puts c into the tree, in place of the change that its cookie has there,
// and returns the node that takes the place of n.
func (t *names) putBelow(n *nameNode, c *dir.Change) *nameNode {
	if n == nil {
		t.n++
		t.kept += nameCharge(c)
		n = &nameNode{key: c.Cookie, change: c}
		n.sum()
		return n
	}
	if c.Cookie&^n.mask() != n.key {
		// The cookie leaves the path above n: branch at the highest bit that differs.
		branch := &nameNode{free: uint8(bits.Len64(c.Cookie ^ n.key))}
		branch.key = c.Cookie &^ branch.mask()
		// The ranges that hold both sides belong to the branch from now on.
		shared := rangesFrom(branch.free)
		for level := range dir.MaxDepth {
			branch.splits.Made[level] = n.splits.Made[level] & shared
			branch.splits.Undone[level] = n.splits.Undone[level] & shared
			n.splits.Made[level] &^= shared
			n.splits.Undone[level] &^= shared
		}
		n.sum()
		d := branch.side(c.Cookie)
		branch.child[d] = t.putBelow(nil, c)
		branch.child[1-d] = n
		branch.sum()
		return branch
	}
	if n.free == 0 {
		t.kept += nameCharge(c) - nameCharge(n.change)
		n.change = c
	} else {
		d := n.side(c.Cookie)
		n.child[d] = t.putBelow(n.child[d], c)
	}
	n.sum()
	return n
}

// dropEqual takes the name of cookie out if its old and new entries are equal.
func (t *names) dropEqual(cookie uint64) {
	if c := t.find(cookie); c != nil && c.Old == c.New {
		t.root = t.removeBelow(t.root, cookie)
	}
}

// removeBelow takes out cookie, which must be there, and returns the node that
// takes the place of n.
func (t *names) removeBelow(n *nameNode, cookie uint64) *nameNode {
	if n.free == 0 {
		t.n--
		t.kept -= nameCharge(n.change)
		return nil
	}
	d := n.side(cookie)
	c := t.removeBelow(n.child[d], cookie)
	if c == nil {
		// A node with one child would break the bound of two nodes for each name. The
		// ranges of n hold the names of the other side too, so their nets stay.
		rest := n.child[1-d]
		for level := range dir.MaxDepth {
			rest.splits.Made[level] |= n.splits.Made[level]
			rest.splits.Undone[level] |= n.splits.Undone[level]
		}
		rest.sum()
		return rest
	}
	n.child[d] = c
	n.sum()
	return n
}

// addSplits adds s to the nets of the ranges around cookie. Each range in s must
// hold a kept name.
func (t *names) addSplits(cookie uint64, s dir.Splits) {
	if t.root != nil && s != (dir.Splits{}) {
		t.root.addSplits(cookie, &s)
	}
}

// addSplits takes from s what the nodes above have left there.
func (n *nameNode) addSplits(cookie uint64, s *dir.Splits) {
	own := rangesFrom(n.free)
	for level := range dir.MaxDepth {
		// A net is -1, 0 or 1, so made and undone cancel each other.
		made := n.splits.Made[level] | s.Made[level]&own
		undone := n.splits.Undone[level] | s.Undone[level]&own
		n.splits.Made[level] = made &^ undone
		n.splits.Undone[level] = undone &^ made
		s.Made[level] &^= own
		s.Undone[level] &^= own
	}
	if n.free != 0 && *s != (dir.Splits{}) {
		n.child[n.side(cookie)].addSplits(cookie, s)
	}
	n.sum()
}

// sum works out the sums of n from its own change and splits and from its children.
func (n *nameNode) sum() {
	var sums dir.Sums
	if n.free == 0 {
		sums.Bytes = int64(n.change.New.Size() - n.change.Old.Size())
		if n.change.New != (dir.Entry{}) {
			sums.Count++
		}
		if n.change.Old != (dir.Entry{}) {
			sums.Count--
		}
	} else {
		low, high := &n.child[0].sums, &n.child[1].sums
		sums.Bytes = low.Bytes + high.Bytes
		sums.Count = low.Count + high.Count
		for level := range sums.Splits {
			sums.Splits[level] = low.Splits[level] + high.Splits[level]
		}
	}
	for level := range sums.Splits {
		sums.Splits[level] += netOf(&n.splits, level, math.MaxUint64)
	}
	n.sums = sums
}
