// Package block is the layer between the filesystem and the object store that
// deals in immutable, named blocks. Its Layer names blocks and fetches them. It
// joins a memory cache of plaintexts, what this mount believes about the objects
// in the bucket, and the scheduler that bounds and joins the requests. Nothing
// uses it yet.
//
// It reaches the bucket only through Objects, and a local cache only through
// Tier. Each fetch runs in one goroutine, which ends before Close returns. No
// plaintext is returned or cached before the sealer has checked it.
//
// It logs a block that is damaged or missing, a damaged entry of the local
// cache, a fetch whose code panicked, and a state machine that refused an event.
// It never logs a plaintext, nor the failure of a store, whose text can quote
// what a server sent.
//
// Spec: docs/adr/0063-the-block-layer-checks-every-fetch-bounds-what-it-holds-and-decides-every-upload.md §2, §4, §6, §7, §9, §10, §12, §18, §19, §20
package block

import (
	"encoding/hex"
	"errors"
	"fmt"

	"strata/internal/seal"
)

var (
	// ErrMissing is wrapped, beside the store's error, by the error for a block
	// that has no object in the bucket.
	ErrMissing = errors.New("no object")

	// ErrDamaged is wrapped, beside the cause, by the error for a block whose
	// object is too long, or fails a check of the sealer.
	ErrDamaged = errors.New("damaged")

	// ErrInvalid is wrapped by the error for an argument that can name no block.
	// It is a fault of the caller, and says nothing about the bucket.
	ErrInvalid = errors.New("invalid reference or plaintext")

	// ErrClosed is the result of every call that the closed layer refuses, and of
	// every call that waited when it closed.
	ErrClosed = errors.New("the block layer is closed")
)

// Error is how a block operation fails, except when the caller's own context
// ended. So a caller that gets one knows that its context did not end the call,
// even if Err matches context.DeadlineExceeded. Callers that waited for one
// flight share one *Error, so nobody may change it.
type Error struct {
	Op  string // "fetch" or "store"
	Ref Ref
	Err error
}

// Error holds the key, the kind and the text of Err. A name is not secret.
func (e *Error) Error() string {
	return fmt.Sprintf("%s %s (%s): %v", e.Op, e.Ref.Key(), e.Ref.Kind, e.Err)
}

// Unwrap returns Err.
func (e *Error) Unwrap() error {
	return e.Err
}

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
