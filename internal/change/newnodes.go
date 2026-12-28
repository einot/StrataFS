// Spec: docs/adr/0068-a-call-that-must-be-durable-waits-for-a-consistency-point-that-it-shares.md §3, §8

package change

import (
	"math"

	"strata/internal/tree"
)

const (
	// rangeLeaves is how many ranges of level 0 share one key of level 1. A
	// range of 1,024 × 1,638 slots has at most 1,024 entries at level 1, so it
	// always fits in one node.
	rangeLeaves = 1024

	// levelOneSpan is the slots of one key of level 1.
	levelOneSpan = rangeLeaves * tree.LeafEntries

	nodeHeaderBytes = 16
	leafEntryBytes  = 40
	upperEntryBytes = 50
	nodeBookBytes   = 1024 // the bookkeeping of one new block
)

// newNodes counts the nodes that a point can make for one tree. A node is
// known by its level and its key, and counts one time. The zero value is empty.
type newNodes struct {
	low    slotMap[struct{}] // the keys of level 0
	middle slotMap[struct{}] // the keys of level 1
	top    bool              // level 2 has one key for all slots
}

// add adds the key of slot at each level, whatever the size of the tree is,
// since the size can change before the charge is asked.
func (c *newNodes) add(slot uint64) {
	c.low.put(slot/tree.LeafEntries, struct{}{}, false)
	c.middle.put(slot/levelOneSpan, struct{}{}, false)
	c.top = true
}

// cut forgets each key whose first slot is slots or later. Each level is
// judged alone.
func (c *newNodes) cut(slots uint64) {
	cutKeys(&c.low, slotRanges(slots, tree.LeafEntries))
	cutKeys(&c.middle, slotRanges(slots, levelOneSpan))
	// The first slot of the key of level 2 is 0.
	if slots == 0 {
		c.top = false
	}
}

// cutKeys removes the keys from limit on. They are collected first, because
// the map must not change while ascend runs.
func cutKeys(m *slotMap[struct{}], limit uint64) {
	var gone []uint64
	for key := range m.ascend(limit, math.MaxUint64) {
		gone = append(gone, key)
	}
	for _, key := range gone {
		m.remove(key)
	}
}

// slotRanges is how many ranges of span slots it takes to hold slots slots. It
// does not overflow for any slots.
func slotRanges(slots, span uint64) uint64 {
	n := slots / span
	if slots%span != 0 {
		n++
	}
	return n
}

// join adds the keys of o, which stays as it is.
func (c *newNodes) join(o *newNodes) {
	for key := range o.low.ascend(0, math.MaxUint64) {
		c.low.put(key, struct{}{}, false)
	}
	for key := range o.middle.ascend(0, math.MaxUint64) {
		c.middle.put(key, struct{}{}, false)
	}
	c.top = c.top || o.top
}

// charge is the charge of the new nodes of a tree of this many slots.
func (c *newNodes) charge(slots uint64) int64 {
	return nodesCharge(c.low.len(), c.middle.len(), c.top, slots)
}

// with is charge as if the places were added. It changes nothing.
func (c *newNodes) with(places []uint64, slots uint64) int64 {
	var more newNodes
	for _, slot := range places {
		more.add(slot)
	}
	return nodesCharge(
		c.low.len()+keysNotIn(&more.low, &c.low),
		c.middle.len()+keysNotIn(&more.middle, &c.middle),
		c.top || more.top,
		slots,
	)
}

// keysNotIn counts the keys of m that have is without.
func keysNotIn(m, have *slotMap[struct{}]) int {
	n := 0
	for key := range m.ascend(0, math.MaxUint64) {
		if _, ok := have.get(key); !ok {
			n++
		}
	}
	return n
}

// nodesCharge charges each node at the largest length that it can have in a
// tree of this many slots, and leaves out a level that the tree does not have.
func nodesCharge(low, middle int, top bool, slots uint64) int64 {
	var sum int64
	if slots > 1 {
		entries := min(tree.LeafEntries, slots)
		sum += int64(low) * int64(nodeHeaderBytes+leafEntryBytes*entries+nodeBookBytes)
	}
	if slots > tree.LeafEntries {
		entries := min(tree.UpperEntries, slotRanges(slots, tree.LeafEntries))
		sum += int64(middle) * int64(nodeHeaderBytes+upperEntryBytes*entries+nodeBookBytes)
	}
	if top && slots > tree.UpperEntries*tree.LeafEntries {
		entries := min(tree.UpperEntries, slotRanges(slots, levelOneSpan))
		sum += int64(nodeHeaderBytes + upperEntryBytes*entries + nodeBookBytes)
	}
	return sum
}
