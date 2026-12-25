package tree

import (
	"encoding/binary"

	"strata/internal/seal"
)

// The byte format of a node (ADR 0064 §1). Offsets in an entry are from its
// first byte.
const (
	nodeMagic   = "SIND"
	nodeVersion = 1

	versionAt  = 4
	levelAt    = 5
	countAt    = 6
	reservedAt = 8
	headerSize = 16

	spanAt         = 32
	usedAt         = 40
	shapeAt        = 48
	leafEntrySize  = 40
	upperEntrySize = 50

	// The bounds of RuleLength. They hold for every grid.
	minNodeSize = headerSize + leafEntrySize
	maxNodeSize = 65536

	shapeHoleFirst uint16 = 1 << 15
	shapeHoleLast  uint16 = 1 << 14
	shapeReserved  uint16 = 7 << 11
	shapeEntries   uint16 = 1<<11 - 1
)

// Shape is what a parent's entry says about a child that is a node. With it, a
// parent can tell whether two children would fit in one node, without a fetch
// (ADR 0064 §1).
type Shape struct {
	Used      uint64 // bytes under it that are not in holes
	Entries   int    // its number of entries
	HoleFirst bool   // its first entry is a hole
	HoleLast  bool   // its last entry is a hole
}

// Entry is one child of a node. A zero Name is a hole.
type Entry struct {
	Name  seal.Name
	Span  uint64
	Child Shape // the zero Shape for a hole, and in a node of level 0
}

// Hole reports whether e is a hole, which is true exactly for the zero Name.
func (e Entry) Hole() bool {
	return e.Name == seal.Name{}
}

// Expect is what the walk knows about a node before it fetches it.
type Expect struct {
	Level int    // 0 to MaxDepth-1
	Span  uint64 // what the parent or the root says that it covers
	Last  bool   // it reaches the end of the file
	Top   bool   // it has no parent, so Child says nothing
	Child Shape  // what the parent's entry says
}

// Node is a checked view of a node's plaintext. It copies nothing, so the
// plaintext must not change while the Node is used: what was checked would then
// not be what is read. The zero Node has no entries.
type Node struct {
	plaintext []byte
	level     int
	shape     Shape
}

// Len is the number of entries.
func (n Node) Len() int {
	return n.shape.Entries
}

// Shape is what an entry for this node must say. A node does not hold its own
// used, which follows from its entries (ADR 0064 §1).
func (n Node) Shape() Shape {
	return n.shape
}

// Entry is entry i. It panics if i is not in 0..Len()-1.
func (n Node) Entry(i int) Entry {
	if i < 0 || i >= n.Len() {
		panic("tree: the index is not that of an entry of the node")
	}
	raw := entryAt(n.plaintext, n.level, i)
	e := Entry{Name: raw.name(), Span: raw.span()}
	if n.level > 0 {
		e.Child = raw.child()
	}
	return e
}

// rawEntry is the bytes of one entry. Every field is read as a big-endian
// number, because most entries above level 0 are not aligned (ADR 0064 §1).
type rawEntry []byte

// entrySize is the length of an entry in a node of the given level.
func entrySize(level int) int {
	if level == 0 {
		return leafEntrySize
	}
	return upperEntrySize
}

// entryAt is entry i of the node of the given level in b.
func entryAt(b []byte, level, i int) rawEntry {
	size := entrySize(level)
	at := headerSize + i*size
	return rawEntry(b[at : at+size])
}

func (e rawEntry) name() seal.Name {
	return seal.Name(e[:spanAt])
}

func (e rawEntry) span() uint64 {
	return binary.BigEndian.Uint64(e[spanAt:])
}

// shapeBits is the shape field. Only an entry above level 0 has one.
func (e rawEntry) shapeBits() uint16 {
	return binary.BigEndian.Uint16(e[shapeAt:])
}

// child is what the entry says about its child. Only an entry above level 0
// says anything.
func (e rawEntry) child() Shape {
	bits := e.shapeBits()
	return Shape{
		Used:      binary.BigEndian.Uint64(e[usedAt:]),
		Entries:   int(bits & shapeEntries),
		HoleFirst: bits&shapeHoleFirst != 0,
		HoleLast:  bits&shapeHoleLast != 0,
	}
}

// DecodeNode checks plaintext by the rules of ADR 0064 §8, and reports the first
// that fails. The error is a *MalformedError with a zero Ref, or ErrInvalid for
// the zero Layout, for a want.Level that is out of range and for a want.Span
// above 2^62. After an error the Node is the zero Node.
//
// It writes nothing to plaintext and allocates nothing for a node that it
// accepts, so no number in the bucket decides how much memory a node takes.
func (l Layout) DecodeNode(plaintext []byte, want Expect) (Node, error) {
	if l.slot == 0 || want.Level < 0 || want.Level >= l.grid.depthMax || want.Span > maxSpan {
		return Node{}, ErrInvalid
	}
	if len(plaintext) < minNodeSize || len(plaintext) > maxNodeSize {
		return Node{}, malformed(RuleLength)
	}
	if string(plaintext[:versionAt]) != nodeMagic {
		return Node{}, malformed(RuleMagic)
	}
	if v := plaintext[versionAt]; v != nodeVersion {
		return Node{}, &MalformedError{Rule: RuleVersion, Version: v}
	}
	if int(plaintext[levelAt]) != want.Level {
		return Node{}, malformed(RuleLevel)
	}
	count := int(binary.BigEndian.Uint16(plaintext[countAt:]))
	if count == 0 || count > l.grid.capacity(want.Level) ||
		headerSize+count*entrySize(want.Level) != len(plaintext) {
		return Node{}, malformed(RuleCount)
	}
	if binary.BigEndian.Uint64(plaintext[reservedAt:]) != 0 {
		return Node{}, malformed(RuleReserved)
	}

	shape := Shape{Entries: count}
	left := want.Span
	afterHole := false
	for i := range count {
		e := entryAt(plaintext, want.Level, i)
		span := e.span()
		hole := e.name() == seal.Name{}

		// Only the end of the file can cut an entry short. The least span is
		// what bounds the fetches of one read (ADR 0064 §8).
		short := span < l.minSpan && !(want.Last && i == count-1)
		if span == 0 || short || (want.Level == 0 && !hole && span > l.slot) {
			return Node{}, malformed(RuleSpan)
		}
		if hole && afterHole {
			return Node{}, malformed(RuleHoles)
		}
		// Hostile spans can wrap a sum, so they are taken from what is left
		// and never added up.
		if span > left {
			return Node{}, malformed(RuleSum)
		}
		left -= span

		used := span
		if want.Level > 0 {
			child := e.child()
			if e.shapeBits()&shapeReserved != 0 {
				return Node{}, malformed(RuleShape)
			}
			if hole && child != (Shape{}) || !hole && !l.grid.possible(want.Level, span, child) {
				return Node{}, malformed(RuleShape)
			}
			used = child.Used
		}
		if !hole {
			// used is at most span, so this sum is at most want.Span.
			shape.Used += used
		}
		if i == 0 {
			shape.HoleFirst = hole
		}
		shape.HoleLast = hole
		afterHole = hole
	}
	if left != 0 {
		return Node{}, malformed(RuleSum)
	}
	// Every entry that is not a hole has added at least 1.
	if shape.Used == 0 {
		return Node{}, malformed(RuleHoles)
	}
	if !want.Top && want.Child != shape {
		return Node{}, malformed(RuleChild)
	}
	return Node{plaintext: plaintext, level: want.Level, shape: shape}, nil
}

// EncodeNode returns the plaintext of a node, in a new slice. It returns
// ErrInvalid for a level or a count out of range, a span of 0, two adjacent
// holes, holes only, spans that sum to more than 2^62, a Child that is
// impossible by ADR 0064 §8, and a Child of a hole or at level 0 that is not the
// zero Shape. It does not know the layout, so it does not check the least or
// the largest span.
func EncodeNode(level int, entries []Entry) ([]byte, error) {
	return realGrid().encodeNode(level, entries)
}

// encodeNode is EncodeNode with the limits of g (ADR 0064 §13). It does not
// judge g, and does not look at g.base.
func (g grid) encodeNode(level int, entries []Entry) ([]byte, error) {
	if level < 0 || level >= g.depthMax || len(entries) == 0 || len(entries) > g.capacity(level) {
		return nil, ErrInvalid
	}
	b := make([]byte, headerSize+len(entries)*entrySize(level))
	copy(b, nodeMagic)
	b[versionAt] = nodeVersion
	b[levelAt] = byte(level)
	binary.BigEndian.PutUint16(b[countAt:], uint16(len(entries)))

	left := maxSpan
	afterHole, data := false, false
	for i, e := range entries {
		hole := e.Hole()
		if e.Span == 0 || e.Span > left || hole && afterHole {
			return nil, ErrInvalid
		}
		left -= e.Span
		afterHole = hole
		data = data || !hole

		raw := entryAt(b, level, i)
		copy(raw, e.Name[:])
		binary.BigEndian.PutUint64(raw[spanAt:], e.Span)

		if level == 0 || hole {
			// The format has no place for it at level 0, and wants zeros for a
			// hole. To drop it silently would hide a fault of the caller.
			if e.Child != (Shape{}) {
				return nil, ErrInvalid
			}
			continue
		}
		// This also bounds Entries, before it is cut to the bits of its field.
		if !g.possible(level, e.Span, e.Child) {
			return nil, ErrInvalid
		}
		bits := uint16(e.Child.Entries)
		if e.Child.HoleFirst {
			bits |= shapeHoleFirst
		}
		if e.Child.HoleLast {
			bits |= shapeHoleLast
		}
		binary.BigEndian.PutUint64(raw[usedAt:], e.Child.Used)
		binary.BigEndian.PutUint16(raw[shapeAt:], bits)
	}
	if !data {
		return nil, ErrInvalid
	}
	return b, nil
}
