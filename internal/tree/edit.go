package tree

import "strata/internal/block"

// Chunk is the whole new content of one slot.
type Chunk struct {
	Index uint64
	Data  []byte // exactly the slot's length in a file of Edit.Size bytes
}

// Edit is every change of a file since its old root (ADR 0064 §6). The old bytes
// at Keep and after it are gone, and read as zeros where no chunk is.
type Edit struct {
	Keep   uint64  // at most the old size and at most Size; 0 drops the old root unseen
	Size   uint64  // the new size
	Chunks []Chunk // by ascending Index, each once, each starting before Size
}

// Block is a block that a new tree needs in the bucket.
type Block struct {
	Ref       block.Ref
	Plaintext []byte // a chunk's is the caller's own Data where Splice did not build it
}
