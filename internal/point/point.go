// Package point is what stands between a call that changes something and the
// consistency points of a mount. It has the loop of such a call: the wait for a permit
// and for room, the looks and the fetches between them, and the change. Of a point it has
// all steps from the sealed set to the end: the new blocks and the new root, the uploads,
// the swap, the end of a doubt, and the giving back. One goroutine for each mount, the
// driver, starts the points, tries them again, and makes the last one. Between them it
// looks for another writer, and moves the view of a read-only mount. internal/bucketfs
// uses the package.
//
// A call takes its permit first, then its room, then the move lock, and then the gate of
// internal/change. It holds no lock while it waits for room, for a block, for a point or
// for a store that fails. All its waits end with its clock, and with the mount.
//
// The package logs a creation that goes on without a block, a call that broke a contract
// inside strata, a fetch for a call that failed inside strata, a block that a point
// fetches although its set should hold it, a point that fails, is in doubt, is late or is
// stored again, a new root directory that a read-only mount cannot read, and the end of a
// mount. No line has the name of a file. Only those of a point that fails or is in doubt,
// of that directory and of the end can have the text of a store.
//
// Spec: docs/adr/0068-a-call-that-must-be-durable-waits-for-a-consistency-point-that-it-shares.md §2, §3, §4, §5, §6, §8, §9, §10, §13, §15
package point

import (
	"context"
	"errors"
	"log/slog"
	"math"
	"sync"
	"time"

	"strata/internal/budget"
	"strata/internal/change"
	"strata/internal/dir"
	"strata/internal/fsm"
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
	MaxDirty int64         // --max-dirty. New refuses less than budget.LeastMaxDirty(MaxChunk)
	Interval time.Duration // --commit-interval. 0 is 5 s, and New refuses a negative one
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

	// driver starts the points. It is nil if only newPoints was called.
	driver *driver

	// The gate for changes reads mode and health without a lock (§10). Every Fire on them
	// is made under mu.
	mode   *fsm.Atomic[mountMode, mountEvent]
	health *fsm.Atomic[storeHealth, healthEvent]

	// ended is closed when the mode leaves Writable, and from the start on a read-only
	// mount.
	ended chan struct{}

	// mu guards the fields below. Whoever has it takes no lock but that of the budget. It
	// can be taken in the hold of the move lock or of the gate of the sets.
	mu        sync.Mutex
	phase     *fsm.Machine[pointPhase, phaseEvent]
	reason    error              // why the mount became Diverged or Halted, or nil
	cancelTry context.CancelFunc // ends the try that runs; nil for none
	stored    uint64             // every set up to this number is durable
	asked     uint64             // the highest number of a set that a call has waited for
	waiting   int                // the calls in Wait and in Flush, and those that the gate holds

	// changed is closed, and made anew, when stored or the mode changes, and when the
	// store answers again. A call takes it before it reads what it waits for, or in the
	// same hold. Else it could miss a change.
	changed chan struct{}

	// space is the last number of Listener.Space.
	space int64

	// Exemption E30 (docs/adr/exemptions.md) covers these two. isLettingGo says that no
	// call may get room until letGo has ended. stoppedIn is the phase that phaseStop left,
	// and zero before. It is written once.
	isLettingGo bool
	stoppedIn   pointPhase
}

// newPoints makes the sets and the budget on Store.Durable, and starts nothing. wake is nil for none. It
// says that a call waits for room and that a point can help. It is a hint and no count: it can come while
// the live set is empty, while a point runs, and while no call gets room (§4). It is called in the
// goroutine of a call, which holds no lock, and must not wait.
//
// It returns ErrInvalid for a nil Store, Blocks, Hasher or Log, for a MaxChunk or a
// MaxDirty that is refused, and for a durable root that no filesystem can have.
//
// TLA+: docs/tla/ConsistencyPoint.tla Init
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
	mode, ended := mountWritable, make(chan struct{})
	if c.ReadOnly {
		mode = mountReadOnly
		close(ended)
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

		mode:    fsm.NewAtomic(mountModes, mode),
		health:  fsm.NewAtomic(storeHealths, healthAnswering),
		phase:   fsm.NewMachine(pointPhases, phaseIdle),
		ended:   ended,
		changed: make(chan struct{}),
		space:   math.MaxInt64,
	}, nil
}

// Sets is for views, for Totals, and for Avoid when a read finds a name whose record is free. Nobody else calls
// its other methods.
func (p *Points) Sets() *change.Sets {
	return p.sets
}
