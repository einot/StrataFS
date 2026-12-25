package dir

import (
	"encoding/binary"

	"strata/internal/seal"
)

// The byte format of a child (ADR 0066 §2). Offsets are from its first byte.
const (
	nodeMagic = "SDIX"

	placeAt   = 32 // start in 7 bytes, then bits in 1
	contentAt = 40 // nodes in 2 bytes, then bytes in 6
	entriesAt = 48 // count
	childSize = 52

	bytesBits = 48 // the width of the field bytes
)

// DecodeNode judges the plaintext of a node by ADR 0066 §9, and reports the first
// rule that is broken. The error is a *MalformedError with a zero Ref, or
// ErrInvalid for an Expect that no block can meet. The result shares no memory
// with plaintext.
func DecodeNode(plaintext []byte, want Expect) ([]Child, error) {
	return decodeNode(plaintext, want, realLimits())
}

// decodeNode is DecodeNode with other limits (ADR 0066 §12).
func decodeNode(p []byte, want Expect, l limits) ([]Child, error) {
	if want.Level < 1 || want.Level > MaxDepth || !want.possible(l) {
		return nil, ErrInvalid
	}
	count, err := readHeader(p, nodeMagic, want.Level, childSize, l.node*childSize, func(count int) bool {
		return count <= l.node && headerSize+count*childSize == len(p)
	})
	if err != nil {
		return nil, err
	}

	// The count gives exactly the length, so this is 72 bytes for each 52 of the
	// input.
	children := make([]Child, count)
	for i := range children {
		children[i] = readChild(p[headerSize+i*childSize:])
	}
	if rule := judgeChildren(want.Level, want.Range, want.Top, children, l); rule != 0 {
		return nil, malformed(rule)
	}
	size, entries := totals(children)
	if size != want.Sum.Bytes || entries != uint64(want.Sum.Count) || !want.Top && count != want.Sum.Nodes {
		return nil, malformed(RuleChild)
	}
	return children, nil
}

// readChild reads the child at the start of p, and judges nothing.
func readChild(p []byte) Child {
	place := binary.BigEndian.Uint64(p[placeAt:])
	content := binary.BigEndian.Uint64(p[contentAt:])
	return Child{
		Name:  seal.Name(p[:placeAt]),
		Range: Range{Start: place >> 8, Bits: uint8(place)},
		Sum: Sum{
			Nodes: int(content >> bytesBits),
			Bytes: content & (1<<bytesBits - 1),
			Count: binary.BigEndian.Uint32(p[entriesAt:]),
		},
	}
}

// judgeChildren judges the children of a node of the given level and range by the
// rules from RuleHole to RuleGrid (ADR 0066 §9), and returns the first that is
// broken, or 0. The decoder and the encoder share it.
func judgeChildren(level int, r Range, top bool, children []Child, l limits) Rule {
	for i, c := range children {
		if c.Name == (seal.Name{}) {
			return RuleHole
		}
		if !c.Range.sound() || !r.holds(c.Range) {
			return RuleRange
		}
		if i > 0 && c.Range.Start <= children[i-1].Range.Start {
			return RuleOrder
		}
		if !c.Sum.possible(level-1, l) {
			return RuleSum
		}
	}
	// A top node with one child is one level too many: the levels end at the
	// first one where the range of all hashes is a cell (ADR 0066 §3).
	if top && len(children) == 1 || !onGrid(level, r, children, l) {
		return RuleGrid
	}
	return 0
}

// onGrid is the test of RuleGrid for the range x and the children in it, of which
// there is at least one (ADR 0066 §9). The other rules of a child must hold.
//
// Each step halves x, so the stack has at most 57 steps, and each child is looked
// at in at most 57 ranges. A child that begins in x cannot reach out of it. A
// longer range around x would then have been that of the child, and the test ends
// at such a range.
func onGrid(level int, x Range, children []Child, l limits) bool {
	if len(children) == 1 && children[0].Range == x {
		return true
	}
	var fits bool
	if level == 1 {
		size, _ := totals(children)
		fits = size <= uint64(l.leaf)
	} else {
		nodes := 0
		for i := range children {
			nodes += children[i].Sum.Nodes
		}
		fits = nodes <= l.node
	}
	if fits || x.Bits == 0 {
		return false
	}

	low, high := x.halves()
	cut := 0
	for i := range children {
		if children[i].Range == x {
			return false
		}
		if children[i].Range.Start < high.Start {
			cut = i + 1
		}
	}
	// A half without children is right, as when all names are in one narrow range.
	return (cut == 0 || onGrid(level, low, children[:cut], l)) &&
		(cut == len(children) || onGrid(level, high, children[cut:], l))
}

// totals sums the bytes and the entries of children that RuleSum accepts. Both
// have 64 bits, since the counts of a hostile node can pass 32.
func totals(children []Child) (size, entries uint64) {
	for i := range children {
		size += children[i].Sum.Bytes
		entries += uint64(children[i].Sum.Count)
	}
	return size, entries
}

// EncodeNode returns the plaintext of a node, in a new slice. r is the range of
// the block, and top says that it has no parent. It returns ErrInvalid for what
// DecodeNode would refuse.
func EncodeNode(level int, r Range, top bool, children []Child) ([]byte, error) {
	return encodeNode(level, r, top, children, realLimits())
}

// encodeNode is EncodeNode with other limits (ADR 0066 §12).
func encodeNode(level int, r Range, top bool, children []Child, l limits) ([]byte, error) {
	if level < 1 || level > MaxDepth || !r.sound() || len(children) == 0 || len(children) > l.node {
		return nil, ErrInvalid
	}
	if judgeChildren(level, r, top, children, l) != 0 {
		return nil, ErrInvalid
	}
	// No parent and no record can say a larger number, so no Expect would fit.
	if _, entries := totals(children); entries > uint64(MaxEntries) {
		return nil, ErrInvalid
	}

	b := newBlock(nodeMagic, level, len(children), len(children)*childSize)
	for _, c := range children {
		// RuleRange and RuleSum have bounded each value to its field.
		place := c.Range.Start<<8 | uint64(c.Range.Bits)
		content := uint64(c.Sum.Nodes)<<bytesBits | c.Sum.Bytes
		b = append(b, c.Name[:]...)
		b = binary.BigEndian.AppendUint64(b, place)
		b = binary.BigEndian.AppendUint64(b, content)
		b = binary.BigEndian.AppendUint32(b, c.Sum.Count)
	}
	return b, nil
}
