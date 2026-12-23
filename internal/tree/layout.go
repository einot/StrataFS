package tree

import "strata/internal/seal"

const (
	// maxSpan bounds a file and every sum of spans. Below it, no sum of an
	// offset and a length can pass 2^63, where an int64 ends (ADR 0064 §9).
	maxSpan uint64 = 1 << 62

	// slotBits is the binary logarithm of the largest number of slots. 2^31 is
	// the largest power of two that always fits in MaxDepth levels (ADR 0064
	// §9).
	slotBits = 31

	// minChunk and chunkUnit are what seal asks of a max-chunk in both modes.
	minChunk  = 4096
	chunkUnit = 1024

	// inodeFileSlot is the length of an inode-file block (ADR 0064 §9).
	inodeFileSlot = 65536
)

// grid holds the numbers of ADR 0064 §2. They are values and not constants so
// that a test can reach the edges of a node with a few slots (§13).
type grid struct {
	base     int // slots in the shortest range; newTrees judges it, and Splice will use it
	leafMax  int // entries in a node of level 0
	upperMax int // entries in a node above level 0
	depthMax int // levels of nodes
}

// realGrid is the grid of the format. It is a function so that nothing can
// change it.
func realGrid() grid {
	return grid{base: LeafEntries, leafMax: LeafEntries, upperMax: UpperEntries, depthMax: MaxDepth}
}

// capacity is the largest number of entries of a node of the given level.
func (g grid) capacity(level int) int {
	if level == 0 {
		return g.leafMax
	}
	return g.upperMax
}

// possible reports whether a node of the given level, above 0, can have a child
// that is a node, spans span and is as child says (ADR 0064 §8). It does not
// look at the ends: a shape with ends that its count cannot have fits no sound
// child, so RuleChild finds it.
func (g grid) possible(level int, span uint64, child Shape) bool {
	return child.Used > 0 && child.Used <= span &&
		child.Entries > 0 && child.Entries <= g.capacity(level-1)
}

// Layout says how a file is cut into leaves. It is a value and cannot be
// changed. The zero Layout is invalid: its methods that return an error return
// ErrInvalid, and MaxSize returns 0 (ADR 0064 §10).
type Layout struct {
	grid    grid
	leaf    seal.Kind // the kind of every leaf, which no entry of a node says
	slot    uint64    // length of every leaf but the last; 0 only in the zero Layout
	minSpan uint64    // least span of an entry that is not the last of its file
	inline  bool      // a file of up to InlineSize bytes is in its inode
}

// DataLayout is the layout of a regular file or a symlink target: leaves of
// maxChunk bytes, and inline content. It returns ErrInvalid if maxChunk is below
// 4096 or not a multiple of 1024. It does not know the cap of a plain
// filesystem, which seal enforces.
func DataLayout(maxChunk uint32) (Layout, error) {
	if maxChunk < minChunk || maxChunk%chunkUnit != 0 {
		return Layout{}, ErrInvalid
	}
	return Layout{
		grid:    realGrid(),
		leaf:    seal.KindData,
		slot:    uint64(maxChunk),
		minSpan: MinSpan,
		inline:  true,
	}, nil
}

// InodeFileLayout is the layout of the inode file: leaves of 65,536 bytes, never
// inline.
func InodeFileLayout() Layout {
	return Layout{
		grid:    realGrid(),
		leaf:    seal.KindInodeFile,
		slot:    inodeFileSlot,
		minSpan: inodeFileSlot,
	}
}

// MaxSize is the largest size of a file: 2^31 slots, and at most 2^62 bytes (ADR
// 0064 §9).
func (l Layout) MaxSize() uint64 {
	// A slot is below 2^32 bytes, so the shift loses nothing.
	return min(l.slot<<slotBits, maxSpan)
}

// Root is the part of an inode that describes its tree (ADR 0064 §1). A Root
// from the bucket is not to be used before CheckRoot has accepted it.
type Root struct {
	Size   uint64           // length of the file in bytes
	Used   uint64           // bytes that are not in holes
	Depth  uint32           // levels of nodes
	Name   seal.Name        // the top block, or the zero name
	Inline [InlineSize]byte // the content of an inline file, then zeros
}

// CheckRoot returns a *MalformedError if r breaks a rule of ADR 0064 §8, and
// ErrInvalid for the zero Layout. It fetches nothing, so it cannot say whether
// Used is that of the top node.
func (l Layout) CheckRoot(r Root) error {
	if l.slot == 0 {
		return ErrInvalid
	}
	if r.Size > l.MaxSize() {
		return malformed(RuleRootSize)
	}
	// A depth above 2^31 would be negative as an int of 32 bits.
	if uint64(r.Depth) > uint64(l.grid.depthMax) {
		return malformed(RuleRootDepth)
	}

	// Each case is one shape of ADR 0064 §1. What the later rules need of it is
	// the range of Used, and how much of Inline is content.
	named := r.Name != seal.Name{}
	var sound bool
	var minUsed, maxUsed uint64
	content := 0
	switch {
	case r.Size == 0: // Empty
		sound = r.Depth == 0 && !named
	case l.inline && r.Size <= InlineSize: // Inline
		sound = r.Depth == 0 && !named
		minUsed, maxUsed = r.Size, r.Size
		content = int(r.Size)
	case r.Depth > 0: // Tree, also of one slot: another chunker could write that (§3)
		sound = named
		minUsed, maxUsed = 1, r.Size
	case named: // Chunk
		sound = r.Size <= l.slot
		minUsed, maxUsed = r.Size, r.Size
	default: // Hole
		sound = true
	}
	if !sound {
		return malformed(RuleRootShape)
	}
	if r.Used < minUsed || r.Used > maxUsed {
		return malformed(RuleRootUsed)
	}
	for _, b := range r.Inline[content:] {
		if b != 0 {
			return malformed(RuleRootInline)
		}
	}
	return nil
}
