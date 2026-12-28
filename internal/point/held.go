package point

import (
	"context"
	"log/slog"
	"sync"

	"strata/internal/block"
	"strata/internal/seal"
	"strata/internal/tree"
)

// heldFirst is the tree.Blocks of one build. It gives the old blocks that the sealed set
// holds, and fetches only one that the set does not hold. That is a fault of strata, but
// one that a fetch can heal (§5).
type heldFirst struct {
	held   func(block.Ref) ([]byte, bool)
	blocks tree.Blocks
	log    *slog.Logger
	set    uint64 // the number of the sealed set

	// mu guards warned, which has each block that the log names already. It is not held
	// during a fetch.
	mu     sync.Mutex
	warned map[block.Ref]struct{}
}

// Name names a new block.
func (h *heldFirst) Name(k seal.Kind, plaintext []byte) (block.Ref, error) {
	return h.blocks.Name(k, plaintext)
}

// Fetch returns an old block. Nobody may change it.
func (h *heldFirst) Fetch(ctx context.Context, r block.Ref) ([]byte, error) {
	if plaintext, ok := h.held(r); ok {
		return plaintext, nil
	}
	if h.isNew(r) {
		h.log.Warn("a consistency point fetches a block that it should hold",
			"block", r.Key(), "kind", r.Kind, "set", h.set)
	}
	return h.blocks.Fetch(ctx, r)
}

// isNew says whether the log does not name r yet, and notes that it does now.
func (h *heldFirst) isNew(r block.Ref) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	if _, ok := h.warned[r]; ok {
		return false
	}
	h.warned[r] = struct{}{}
	return true
}
