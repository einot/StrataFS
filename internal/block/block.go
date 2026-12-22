// Package block is the layer between the filesystem and the object store that
// deals in immutable, named blocks. For now it holds the reference to a block,
// a memory cache of plaintexts, and what this mount believes about the objects
// in the bucket. Nothing uses it yet.
//
// It does no I/O and logs nothing.
//
// Spec: docs/adr/0063-the-block-layer-checks-every-fetch-bounds-what-it-holds-and-decides-every-upload.md §2, §6, §7, §18
package block

import (
	"encoding/hex"

	"strata/internal/seal"
)

// Ref names one block: what it holds, and its name.
type Ref struct {
	Kind seal.Kind
	Name seal.Name
}

// Key is the object key of the block: the kind's prefix, then the name as 64
// lowercase hex characters. The three metadata kinds share a prefix, so two
// Refs that differ can have one key.
func (r Ref) Key() string {
	return r.Kind.Prefix() + hex.EncodeToString(r.Name[:])
}
