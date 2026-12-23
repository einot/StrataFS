// Package block is the layer between the filesystem and the object store that
// deals in immutable, named blocks. For now it holds the reference to a block,
// a memory cache of plaintexts, what this mount believes about the objects in
// the bucket, and the scheduler that bounds and joins the requests. Nothing uses
// it yet.
//
// It does no I/O of its own: the scheduler runs the code that it is given, each
// fetch in a goroutine that ends before the scheduler has closed. It logs only a
// fetch whose code panicked, and a state machine that refused an event, and
// never a plaintext.
//
// Spec: docs/adr/0063-the-block-layer-checks-every-fetch-bounds-what-it-holds-and-decides-every-upload.md §2, §6, §7, §9, §12, §18, §19
package block

import (
	"encoding/hex"
	"errors"

	"strata/internal/seal"
)

// ErrClosed is the result of every call that the closed layer refuses, and of
// every call that waited when it closed.
var ErrClosed = errors.New("the block layer is closed")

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
