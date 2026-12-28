// Package budget bounds the memory of the changes that no point has stored yet.
// They wait in two sets, the live one and the sealed one. A call takes room
// here before it changes anything. The limit B of one set follows the speed of
// the store, so that a full set is about 12 s of upload.
//
// The amounts, the limit and the lines have no named states, so there is no
// internal/fsm table here: exemption E23 (docs/adr/exemptions.md) covers the
// package.
//
// Spec: docs/adr/0068-a-call-that-must-be-durable-waits-for-a-consistency-point-that-it-shares.md §8, §13
package budget

import (
	"container/list"
	"context"
	"errors"
	"math"
	"math/bits"
	"sync"
	"time"
)

const (
	mib = 1 << 20

	// pointTime is how long the upload of a full set may take.
	pointTime = 12 * time.Second
)

// ErrInvalid is the result for an argument that breaks a contract.
var ErrInvalid = errors.New("invalid argument")

// LeastLimit is the least B: two chunks and 3 MiB, and not below 5 MiB.
func LeastLimit(maxChunk uint32) int64 {
	return max(2*int64(maxChunk)+3*mib, 5*mib)
}

// LeastMaxDirty is the least --max-dirty: twice LeastLimit.
func LeastMaxDirty(maxChunk uint32) int64 {
	return 2 * LeastLimit(maxChunk)
}

// Config is what New needs.
type Config struct {
	MaxDirty int64  // --max-dirty
	MaxChunk uint32 // the largest chunk of the filesystem
	Waits    func() // called each time that a call begins to wait for room; nil for none
}

// Budget gives out the room of §8. All its methods can run at the same time.
//
// mu is a leaf lock: no other lock is taken, no function of a caller runs and
// nothing waits under it. So Set and Spend may be called with other locks held.
type Budget struct {
	least int64 // the bounds of limit
	most  int64
	waits func()

	mu     sync.Mutex
	limit  int64 // B. At most half of an int64, so 2 × B cannot overflow
	space  int64
	live   int64
	sealed int64
	rooms  int64 // the sum of all rooms

	// The waiting calls, each line in the order of Take. Every change of the
	// amounts ends with serveLocked, so between two holds of mu the first call
	// that waits never fits.
	calls list.List
	bulk  list.List
}

// waiter is one call of Take.
type waiter struct {
	need  int64
	line  *list.List
	place *list.Element // nil once the call has its room
	ready chan struct{} // closed when the call gets its room
}

// New returns ErrInvalid for a MaxDirty below LeastMaxDirty, and for a MaxChunk
// of 0.
func New(c Config) (*Budget, error) {
	if c.MaxChunk == 0 || c.MaxDirty < LeastMaxDirty(c.MaxChunk) {
		return nil, ErrInvalid
	}
	least := LeastLimit(c.MaxChunk)
	return &Budget{
		least: least,
		most:  c.MaxDirty / 2,
		waits: c.Waits,
		limit: least,
		space: math.MaxInt64,
	}, nil
}

// Take waits for room. After the end of ctx it returns ctx.Err(), and no room is taken. need is above
// 0, else ErrInvalid. bulk calls come after all others that wait.
func (b *Budget) Take(ctx context.Context, need int64, bulk bool) (*Room, error) {
	if need <= 0 {
		return nil, ErrInvalid
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	w, waiting := b.join(need, bulk)
	// Deferred, since Waits can panic. A call that stayed in the line after
	// that would stop everybody behind it for good.
	kept := false
	defer func() {
		if !kept {
			b.leave(w)
		}
	}()

	if waiting {
		if b.waits != nil {
			b.waits()
		}
		select {
		case <-w.ready:
		case <-ctx.Done():
		}
		// If both have happened, select can choose either, and the end of ctx
		// is what counts.
		if err := ctx.Err(); err != nil {
			return nil, err
		}
	}
	kept = true
	return &Room{budget: b, size: need}, nil
}

// join puts a call into its line, and says whether it has to wait there.
func (b *Budget) join(need int64, bulk bool) (w *waiter, waiting bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	w = &waiter{need: need, line: &b.calls, ready: make(chan struct{})}
	if bulk {
		w.line = &b.bulk
	}
	w.place = w.line.PushBack(w)
	b.serveLocked()
	return w, w.place != nil
}

// leave takes a call out of its line, or gives back the room that it got.
func (b *Budget) leave(w *waiter) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if w.place != nil {
		w.line.Remove(w.place)
		w.place = nil
	} else {
		b.rooms -= w.need
	}
	b.serveLocked()
}

// serveLocked gives room to the calls that wait, in their order, until one does
// not fit. mu must be held.
func (b *Budget) serveLocked() {
	for {
		first := b.calls.Front()
		if first == nil {
			first = b.bulk.Front()
		}
		if first == nil {
			return
		}
		w := first.Value.(*waiter)
		if !b.fitsLocked(w.need) {
			return
		}
		w.line.Remove(first)
		w.place = nil
		b.rooms += w.need
		close(w.ready)
	}
}

// fitsLocked says whether there is room for need now. mu must be held.
func (b *Budget) fitsLocked(need int64) bool {
	one := addCapped(addCapped(b.live, b.rooms), need)
	both := addCapped(one, b.sealed)
	if both > b.space {
		return false
	}
	if need > b.limit {
		return b.live == 0 && b.sealed == 0 && b.rooms == 0
	}
	return one <= b.limit && both <= 2*b.limit
}

// addCapped adds two numbers that are not below 0. A sum that is too large for
// an int64 becomes the largest one, which is above every 2 × B.
func addCapped(x, y int64) int64 {
	if x > math.MaxInt64-y {
		return math.MaxInt64
	}
	return x + y
}

// Set says what the two sets are charged now. The caller orders its calls.
func (b *Budget) Set(live, sealed int64) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.setLocked(live, sealed)
	b.serveLocked()
}

// setLocked takes a charge below 0 as 0: a fault in the count of a caller must
// not give out more room than there is. mu must be held.
func (b *Budget) setLocked(live, sealed int64) {
	b.live, b.sealed = max(live, 0), max(sealed, 0)
}

// Stored tells of a stored point that sent this many bytes in this time, and sets B by §8. A
// number that is not above 0 changes nothing.
func (b *Budget) Stored(sent int64, took time.Duration) {
	if sent <= 0 || took <= 0 {
		return
	}
	full := sentInPointTime(sent, took)

	b.mu.Lock()
	defer b.mu.Unlock()
	limit := b.limit
	if took > pointTime {
		limit = full
	} else if full >= 2*limit {
		limit *= 2
	}
	b.limit = min(max(limit, b.least), b.most)
	b.serveLocked()
}

// sentInPointTime is sent × 12 s ÷ took, rounded down, and at most
// math.MaxInt64. Both arguments are above 0.
func sentInPointTime(sent int64, took time.Duration) int64 {
	hi, lo := bits.Mul64(uint64(sent), uint64(pointTime))
	if hi >= uint64(took) {
		return math.MaxInt64 // the quotient needs more than 64 bits, and Div64 would panic
	}
	quotient, _ := bits.Div64(hi, lo, uint64(took))
	return int64(min(quotient, math.MaxInt64))
}

// SetSpace bounds both sets and all rooms together, beside MaxDirty. It begins at math.MaxInt64.
func (b *Budget) SetSpace(n int64) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.space = n
	b.serveLocked()
}

// Limit is B.
func (b *Budget) Limit() int64 {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.limit
}

// Waiting is the number of calls that wait for room.
func (b *Budget) Waiting() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.calls.Len() + b.bulk.Len()
}

// Amounts is what the two sets are charged and the sum of all rooms, all three of one moment.
func (b *Budget) Amounts() (live, sealed, rooms int64) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.live, b.sealed, b.rooms
}

// Room is what one call has. One goroutine uses it.
type Room struct {
	budget *Budget
	size   int64
}

// Size is the room in bytes. It is 0 after Return and Spend.
func (r *Room) Size() int64 { return r.size }

// Return gives the room back. A second call does nothing.
func (r *Room) Return() {
	if r.size == 0 {
		return
	}
	b := r.budget
	b.mu.Lock()
	defer b.mu.Unlock()
	b.rooms -= r.size
	r.size = 0
	b.serveLocked()
}

// Spend is Set and Return in one step, so that no other call gets the room between them. Without
// room it is Set alone.
func (r *Room) Spend(live, sealed int64) {
	b := r.budget
	b.mu.Lock()
	defer b.mu.Unlock()
	b.setLocked(live, sealed)
	b.rooms -= r.size
	r.size = 0
	b.serveLocked()
}
