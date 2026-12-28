// Package point is what stands between a call that changes something and the
// consistency points of a mount. It has the loop of such a call: the wait for a permit
// and for room, the looks and the fetches between them, and the change. Of a point it has
// all steps from the sealed set to the end: the new blocks and the new root, the uploads,
// the swap, the end of a doubt, and the giving back. What starts a point and tries it
// again is not there yet, and nothing uses the package yet.
//
// A call takes its permit first, then its room, then the move lock, and then the gate of
// internal/change. It holds no lock while it waits for room or for a block. All its waits
// end with its clock.
//
// The package logs a creation that goes on without a block, a call that broke a contract
// inside strata, and a block that a point fetches although its set should hold it. No
// line has the name of a file or the text of a store.
//
// Spec: docs/adr/0068-a-call-that-must-be-durable-waits-for-a-consistency-point-that-it-shares.md §2, §3, §4, §5, §8, §9, §13, §15
package point

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"strata/internal/budget"
	"strata/internal/change"
	"strata/internal/dir"
	"strata/internal/tree"
)

// ErrInvalid is the result for an argument or a call that breaks a contract.
var ErrInvalid = errors.New("invalid argument")

// Config is what the points of a mount need.
type Config struct {
	Store    Store       // §15
	Blocks   tree.Blocks // every fetch goes through it, and every name comes from it
	Hasher   dir.Hasher
	MaxChunk uint32
	MaxDirty int64
	Interval time.Duration // --commit-interval
	ReadOnly bool

	// Permit is sunrpc.TakePermit; nil for none.
	Permit func(ctx context.Context, bulk bool) error

	Clock Clock // nil for that of the system
	Log   *slog.Logger
}

// Points is the consistency points of one mount. All its methods can run at the same time.
type Points struct {
	sets   *change.Sets
	budget *budget.Budget
	store  Store
	blocks tree.Blocks
	hasher dir.Hasher
	layout tree.Layout                                // of the data of files
	permit func(ctx context.Context, bulk bool) error // nil for none
	clock  Clock
	log    *slog.Logger
	wake   func() // nil for none
	least  int64  // the least B

	// moves is the move lock (§2): whoever has put the element in holds it. It is no
	// sync.Mutex, since a wait for it ends with the clock of the call.
	moves chan struct{}
}

// newPoints makes the sets and the budget on Store.Durable, and starts nothing. wake is nil for none. It
// says that a call waits for room and that a point can help. It is a hint and no count: it can come while
// the live set is empty, while a point runs, and while no call gets room (§4). It is called in the
// goroutine of a call, which holds no lock, and must not wait.
//
// It returns ErrInvalid for a nil Store, Blocks, Hasher or Log, for a MaxChunk or a
// MaxDirty that is refused, and for a durable root that no filesystem can have.
func newPoints(c Config, wake func()) (*Points, error) {
	if c.Store == nil || c.Blocks == nil || c.Hasher == nil || c.Log == nil {
		return nil, ErrInvalid
	}
	layout, err := tree.DataLayout(c.MaxChunk)
	if err != nil {
		return nil, ErrInvalid
	}
	room, err := budget.New(budget.Config{MaxDirty: c.MaxDirty, MaxChunk: c.MaxChunk, Waits: wake})
	if err != nil {
		return nil, ErrInvalid
	}
	root, counter := c.Store.Durable()
	sets, err := change.New(change.Config{MaxChunk: c.MaxChunk, Hasher: c.Hasher, Charged: room.Set}, root, counter)
	if err != nil {
		return nil, ErrInvalid
	}
	clock := c.Clock
	if clock == nil {
		clock = systemClock{}
	}
	return &Points{
		sets:   sets,
		budget: room,
		store:  c.Store,
		blocks: c.Blocks,
		hasher: c.Hasher,
		layout: layout,
		permit: c.Permit,
		clock:  clock,
		log:    c.Log,
		wake:   wake,
		least:  budget.LeastLimit(c.MaxChunk),
		moves:  make(chan struct{}, 1),
	}, nil
}

// Sets is for views. Nobody else calls its other methods.
func (p *Points) Sets() *change.Sets {
	return p.sets
}
