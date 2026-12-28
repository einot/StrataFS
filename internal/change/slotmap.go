// Spec: docs/adr/0068-a-call-that-must-be-durable-waits-for-a-consistency-point-that-it-shares.md §3, §8

package change

import (
	"iter"
	"math/bits"
)

// slotMap is an ordered map from a slot to a value that counts the slots
// marked as zero chunks in any range. It is a binary tree over the bits of the
// slot with a branch only where two slots differ, so no path is longer than 64
// steps whatever the number of slots. The zero value is empty.
type slotMap[V any] struct {
	root *slotNode[V]
	n    int
}

// slotNode is a leaf if free is 0, and an inner node with two children if not.
type slotNode[V any] struct {
	key   uint64 // the slot of a leaf; the bits that all slots below share, the rest zero
	zeros uint64 // the marked slots at and below this node
	child [2]*slotNode[V]
	val   V     // zero in an inner node, so that no removed value stays reachable
	free  uint8 // the low bits in which the slots below can differ, 0 to 64
}

// mask covers the bits that are free below n. A shift by 64 gives 0 in Go, so
// the mask of a node with 64 free bits is all ones.
func (n *slotNode[V]) mask() uint64 {
	return uint64(1)<<n.free - 1
}

// side is the child of the inner node n under which slot belongs.
func (n *slotNode[V]) side(slot uint64) uint64 {
	return slot >> (n.free - 1) & 1
}

func (m *slotMap[V]) len() int {
	return m.n
}

func (m *slotMap[V]) get(slot uint64) (V, bool) {
	n := m.root
	for n != nil && n.free != 0 {
		n = n.child[n.side(slot)]
	}
	// The way down does not look at the skipped bits, so the leaf decides.
	if n == nil || n.key != slot {
		var none V
		return none, false
	}
	return n.val, true
}

// put sets the value and the mark of slot, and replaces both if it is there.
func (m *slotMap[V]) put(slot uint64, v V, isZero bool) {
	var zeros uint64
	if isZero {
		zeros = 1
	}
	m.root = m.putBelow(m.root, slot, v, zeros)
}

// putBelow returns the node that takes the place of n.
func (m *slotMap[V]) putBelow(n *slotNode[V], slot uint64, v V, zeros uint64) *slotNode[V] {
	if n == nil {
		m.n++
		return &slotNode[V]{key: slot, val: v, zeros: zeros}
	}
	if slot&^n.mask() != n.key {
		// slot leaves the path above n: branch at the highest bit that differs.
		branch := &slotNode[V]{free: uint8(bits.Len64(slot ^ n.key)), zeros: zeros + n.zeros}
		branch.key = slot &^ branch.mask()
		d := branch.side(slot)
		branch.child[d] = m.putBelow(nil, slot, v, zeros)
		branch.child[1-d] = n
		return branch
	}
	if n.free == 0 {
		n.val, n.zeros = v, zeros
		return n
	}
	d := n.side(slot)
	n.child[d] = m.putBelow(n.child[d], slot, v, zeros)
	n.zeros = n.child[0].zeros + n.child[1].zeros
	return n
}

// remove takes slot out of the map, and does nothing if it is not there.
func (m *slotMap[V]) remove(slot uint64) {
	m.root = m.removeBelow(m.root, slot)
}

// removeBelow returns the node that takes the place of n.
func (m *slotMap[V]) removeBelow(n *slotNode[V], slot uint64) *slotNode[V] {
	if n == nil || slot&^n.mask() != n.key {
		return n
	}
	if n.free == 0 {
		m.n--
		return nil
	}
	d := n.side(slot)
	c := m.removeBelow(n.child[d], slot)
	if c == nil {
		// A node with one child would break the bound of one inner node for
		// each value.
		return n.child[1-d]
	}
	n.child[d] = c
	n.zeros = n.child[0].zeros + n.child[1].zeros
	return n
}

// zeros counts the marked slots from first to end, without end.
func (m *slotMap[V]) zeros(first, end uint64) uint64 {
	if end <= first {
		return 0
	}
	return m.zerosBefore(end) - m.zerosBefore(first)
}

// zerosBefore counts the marked slots less than end, on one path.
func (m *slotMap[V]) zerosBefore(end uint64) uint64 {
	var sum uint64
	n := m.root
	for n != nil && n.key < end {
		if n.key|n.mask() < end {
			return sum + n.zeros
		}
		// A leaf has returned or ended the loop by now, so n is an inner node.
		d := n.side(end)
		if d == 1 {
			sum += n.child[0].zeros
		}
		n = n.child[d]
	}
	return sum
}

// ascend gives the slots from first to end, without end, in ascending order.
// Nobody may change the map while it runs.
func (m *slotMap[V]) ascend(first, end uint64) iter.Seq2[uint64, V] {
	return func(yield func(uint64, V) bool) {
		if first < end {
			m.root.walk(first, end-1, yield)
		}
	}
}

// walk gives the slots at and below n from first to last, with last, and
// reports false when the loop has stopped. It does not enter a subtree that
// lies outside of the range.
func (n *slotNode[V]) walk(first, last uint64, yield func(uint64, V) bool) bool {
	if n == nil || n.key > last || n.key|n.mask() < first {
		return true
	}
	if n.free == 0 {
		return yield(n.key, n.val)
	}
	return n.child[0].walk(first, last, yield) && n.child[1].walk(first, last, yield)
}
