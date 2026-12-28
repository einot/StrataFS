// Package budget_test tests the room for changes and the limit B of one set.
//
// Spec: ADR 0068 §8 (the bounds) and §13 (the contract of internal/budget).
// The tests use only the exported API. A comment "rule N" names a rule of that
// contract:
//
//  1. When a need gets room: B, 2 x B, and a need above B.
//  2. The space of SetSpace, beside rule 1.
//  3. The order of the calls that wait.
//  4. When the line is looked at again.
//  5. The end of a ctx.
//  6. Waits.
//  7. How a stored point sets B.
//  8. Spend after Return or Spend.
//  9. What New refuses, and that no room is taken back.
package budget_test

import (
	"context"
	"errors"
	"fmt"
	"math"
	"math/big"
	"math/rand"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"strata/internal/budget"
)

const (
	mib = 1 << 20

	// least is the least B with chunks of 1 MiB, where B starts.
	least int64 = 5 * mib

	// bound ends each wait of a test that something must happen in.
	bound = 20 * time.Second
)

// result is what one Take returned.
type result struct {
	room *budget.Room
	err  error
}

// call is a Take that runs on its own goroutine.
type call struct {
	need   int64
	cancel context.CancelFunc
	done   chan result
}

// newBudget makes a budget for chunks of 1 MiB and a --max-dirty of 256 MiB.
func newBudget(t *testing.T, waits func()) *budget.Budget {
	t.Helper()
	return newBudgetOf(t, budget.Config{MaxDirty: 256 * mib, MaxChunk: mib, Waits: waits})
}

func newBudgetOf(t *testing.T, c budget.Config) *budget.Budget {
	t.Helper()
	b, err := budget.New(c)
	if err != nil {
		t.Fatalf("New(MaxDirty %d, MaxChunk %d): %v", c.MaxDirty, c.MaxChunk, err)
	}
	return b
}

// begin starts a Take and does not say if it waits.
func begin(t *testing.T, b *budget.Budget, need int64, bulk bool) *call {
	t.Helper()
	return beginWith(t, context.Background(), b, need, bulk)
}

// beginWith is begin with a ctx that can end by itself.
func beginWith(t *testing.T, parent context.Context, b *budget.Budget, need int64, bulk bool) *call {
	t.Helper()
	ctx, cancel := context.WithCancel(parent)
	t.Cleanup(cancel)
	c := &call{need: need, cancel: cancel, done: make(chan result, 1)}
	go func() {
		room, err := b.Take(ctx, need, bulk)
		c.done <- result{room, err}
	}()
	return c
}

// wait starts a Take that must wait, and returns when it is in the line.
func wait(t *testing.T, b *budget.Budget, need int64, bulk bool) *call {
	t.Helper()
	want := b.Waiting() + 1
	c := begin(t, b, need, bulk)
	deadline := time.Now().Add(bound)
	for b.Waiting() != want {
		select {
		case r := <-c.done:
			t.Fatalf("Take(%d, bulk %v) returned with error %v, want it to wait", need, bulk, r.err)
		default:
		}
		if time.Now().After(deadline) {
			t.Fatalf("Take(%d, bulk %v): Waiting() = %d, want %d", need, bulk, b.Waiting(), want)
		}
		runtime.Gosched()
	}
	return c
}

// result returns what the call got, and does not wait longer than bound.
func (c *call) result(t *testing.T) result {
	t.Helper()
	select {
	case r := <-c.done:
		return r
	case <-time.After(bound):
		t.Fatalf("Take(%d) did not return", c.need)
		return result{}
	}
}

// gets makes sure that the call gets its room.
func (c *call) gets(t *testing.T) *budget.Room {
	t.Helper()
	r := c.result(t)
	if r.err != nil || r.room == nil {
		t.Fatalf("Take(%d) = room %v, error %v, want a room", c.need, r.room != nil, r.err)
	}
	if got := r.room.Size(); got != c.need {
		t.Fatalf("Size() = %d after Take(%d)", got, c.need)
	}
	return r.room
}

// fails makes sure that the call ends with this error and without a room.
func (c *call) fails(t *testing.T, want error) {
	t.Helper()
	r := c.result(t)
	if !errors.Is(r.err, want) {
		t.Fatalf("Take(%d): error %v, want %v", c.need, r.err, want)
	}
	if r.room != nil {
		t.Fatalf("Take(%d) returned a room and the error %v", c.need, r.err)
	}
}

// fit takes room that must be there.
func fit(t *testing.T, b *budget.Budget, need int64, bulk bool) *budget.Room {
	t.Helper()
	return begin(t, b, need, bulk).gets(t)
}

// still makes sure that exactly n calls wait, and that these are among them. It
// gives other goroutines many turns, so that a wrong wake-up can show itself.
func still(t *testing.T, b *budget.Budget, n int, calls ...*call) {
	t.Helper()
	for range 200 {
		if got := b.Waiting(); got != n {
			t.Fatalf("Waiting() = %d, want %d", got, n)
		}
		for _, c := range calls {
			select {
			case r := <-c.done:
				t.Fatalf("Take(%d) returned with error %v, want it to wait", c.need, r.err)
			default:
			}
		}
		runtime.Gosched()
	}
}

// noFit makes sure that this need has to wait, and takes the call back.
func noFit(t *testing.T, b *budget.Budget, need int64, bulk bool) {
	t.Helper()
	before := b.Waiting()
	c := wait(t, b, need, bulk)
	still(t, b, before+1, c)
	c.cancel()
	c.fails(t, context.Canceled)
	if got := b.Waiting(); got != before {
		t.Fatalf("Waiting() = %d after a call gave up, want %d", got, before)
	}
}

// free makes sure that exactly n bytes of B are free.
func free(t *testing.T, b *budget.Budget, n int64) {
	t.Helper()
	noFit(t, b, n+1, false)
	if n > 0 {
		fit(t, b, n, false).Return()
	}
}

// grow doubles B until it is want.
func grow(t *testing.T, b *budget.Budget, want int64) {
	t.Helper()
	for i := 0; i < 20 && b.Limit() < want; i++ {
		b.Stored(512*mib, time.Second)
	}
	limit(t, b, want)
}

func limit(t *testing.T, b *budget.Budget, want int64) {
	t.Helper()
	if got := b.Limit(); got != want {
		t.Fatalf("Limit() = %d, want %d", got, want)
	}
}

// TestLeastLimit covers ADR 0068 §8: the least B is two chunks and 3 MiB, and
// not below 5 MiB. The least --max-dirty is twice that.
func TestLeastLimit(t *testing.T) {
	for _, c := range []struct {
		chunk uint32
		want  int64
	}{
		{4 << 10, 5 * mib},
		{700 << 10, 5 * mib},
		{mib, 5 * mib},
		{mib + 1, 5*mib + 2},
		{16 * mib, 35 * mib},
		{32 * mib, 67 * mib},
		{math.MaxUint32, 2*math.MaxUint32 + 3*mib},
	} {
		if got := budget.LeastLimit(c.chunk); got != c.want {
			t.Errorf("LeastLimit(%d) = %d, want %d", c.chunk, got, c.want)
		}
		if got := budget.LeastMaxDirty(c.chunk); got != 2*c.want {
			t.Errorf("LeastMaxDirty(%d) = %d, want %d", c.chunk, got, 2*c.want)
		}
	}
}

// TestNew covers rule 9, and where B starts (rule 7).
func TestNew(t *testing.T) {
	for _, chunk := range []uint32{4 << 10, 700 << 10, mib, 16 * mib, 32 * mib} {
		dirty := budget.LeastMaxDirty(chunk)
		b := newBudgetOf(t, budget.Config{MaxDirty: dirty, MaxChunk: chunk})
		limit(t, b, budget.LeastLimit(chunk))
		if got := b.Waiting(); got != 0 {
			t.Errorf("Waiting() = %d on a new budget, want 0", got)
		}
		if _, err := budget.New(budget.Config{MaxDirty: dirty - 1, MaxChunk: chunk}); !errors.Is(err, budget.ErrInvalid) {
			t.Errorf("New(MaxDirty %d, MaxChunk %d): error %v, want ErrInvalid", dirty-1, chunk, err)
		}
	}
	for _, c := range []budget.Config{
		{MaxDirty: 256 * mib, MaxChunk: 0},
		{MaxDirty: 0, MaxChunk: mib},
		{MaxDirty: -1, MaxChunk: mib},
		{MaxDirty: math.MinInt64, MaxChunk: mib},
	} {
		if _, err := budget.New(c); !errors.Is(err, budget.ErrInvalid) {
			t.Errorf("New(MaxDirty %d, MaxChunk %d): error %v, want ErrInvalid", c.MaxDirty, c.MaxChunk, err)
		}
	}
	limit(t, newBudget(t, nil), least)
}

// TestRoomAtTheEdges covers rule 1: the exact edges of B and of 2 x B, and one
// byte above each.
func TestRoomAtTheEdges(t *testing.T) {
	for _, c := range []struct {
		name               string
		live, sealed, room int64
		need               int64
		fits               bool
	}{
		{"B with nothing else", 0, 0, 0, 5 * mib, true},
		{"B with the live set", 3 * mib, 0, 0, 2 * mib, true},
		{"above B with the live set", 3 * mib, 0, 0, 2*mib + 1, false},
		{"B with a room", 0, 0, 3 * mib, 2 * mib, true},
		{"above B with a room", 0, 0, 3 * mib, 2*mib + 1, false},
		{"B with the live set and a room", 2 * mib, 0, 2 * mib, mib, true},
		{"above B with the live set and a room", 2 * mib, 0, 2 * mib, mib + 1, false},
		{"2B with a full sealed set", 0, 5 * mib, 0, 5 * mib, true},
		{"above 2B with a sealed set above B", 0, 5*mib + 1, 0, 5 * mib, false},
		{"2B with both sets", mib, 8 * mib, 0, mib, true},
		{"above 2B with both sets", mib, 8 * mib, 0, mib + 1, false},
		{"2B with both sets and a room", mib, 7 * mib, mib, mib, true},
		{"above 2B with both sets and a room", mib, 7 * mib, mib, mib + 1, false},
		{"one byte beside a full live set", 5 * mib, 0, 0, 1, false},
		{"one byte beside two full sets", 5 * mib, 5 * mib, 0, 1, false},
		{"one byte beside a live set above B", 7 * mib, 0, 0, 1, false},
		{"one byte beside a sealed set of 2B", 0, 10 * mib, 0, 1, false},
	} {
		for _, bulk := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s, bulk %v", c.name, bulk), func(t *testing.T) {
				var waits atomic.Int64
				b := newBudget(t, func() { waits.Add(1) })
				if c.room > 0 {
					fit(t, b, c.room, false)
				}
				b.Set(c.live, c.sealed)
				if !c.fits {
					noFit(t, b, c.need, bulk)
					return
				}
				fit(t, b, c.need, bulk)
				if got := waits.Load(); got != 0 {
					t.Errorf("a call that fits waited %d times", got)
				}
			})
		}
	}
}

// TestNeedMustBeAboveZero covers the contract of Take: any other need is
// ErrInvalid, takes no room and never waits.
func TestNeedMustBeAboveZero(t *testing.T) {
	var waits atomic.Int64
	b := newBudget(t, func() { waits.Add(1) })
	for _, need := range []int64{0, -1, math.MinInt64} {
		begin(t, b, need, false).fails(t, budget.ErrInvalid)
		begin(t, b, need, true).fails(t, budget.ErrInvalid)
	}
	if got := waits.Load(); got != 0 {
		t.Errorf("Waits ran %d times, want 0", got)
	}
	fit(t, b, least, false)
}

// TestNeedAboveTheLimit covers rule 1: a need above B gets room only if both
// sets and all rooms are 0.
func TestNeedAboveTheLimit(t *testing.T) {
	// The needs are one byte above B, above 2 x B, and above --max-dirty.
	for _, need := range []int64{least + 1, 11 * mib, 300 * mib} {
		t.Run(fmt.Sprintf("need %d", need), func(t *testing.T) {
			b := newBudget(t, nil)
			fit(t, b, need, false).Return()

			b.Set(1, 0)
			c := wait(t, b, need, false)
			still(t, b, 1, c)
			b.Set(0, 1)
			still(t, b, 1, c)
			b.Set(0, 0)
			room := c.gets(t)

			// While it has its room, nobody else gets any.
			small := wait(t, b, 1, false)
			still(t, b, 1, small)
			room.Return()
			one := small.gets(t)

			// A room of one byte is enough to make it wait.
			c = wait(t, b, need, true)
			still(t, b, 1, c)
			one.Return()
			c.gets(t).Return()
			fit(t, b, least, false)
		})
	}
}

// TestLargestNeed covers rule 1 at the end of the numbers: a sum that does not
// fit in an int64 is above the limit, not below it.
func TestLargestNeed(t *testing.T) {
	b := newBudget(t, nil)
	room := fit(t, b, math.MaxInt64, false)
	noFit(t, b, 1, false)
	noFit(t, b, math.MaxInt64, false)
	room.Return()
	b.Set(1, 0)
	noFit(t, b, math.MaxInt64, false)
	free(t, b, least-1)
}

// TestOrderInOneClass covers rule 3: each line is first in, first out.
func TestOrderInOneClass(t *testing.T) {
	for _, bulk := range []bool{false, true} {
		t.Run(fmt.Sprintf("bulk %v", bulk), func(t *testing.T) {
			b := newBudget(t, nil)
			b.Set(least, 0)
			var calls []*call
			for range 6 {
				calls = append(calls, wait(t, b, 3*mib, bulk))
			}
			still(t, b, len(calls), calls...)

			// Only one of them fits at a time.
			b.Set(0, 0)
			for i, c := range calls {
				room := c.gets(t)
				rest := calls[i+1:]
				still(t, b, len(rest), rest...)
				room.Return()
			}
		})
	}
}

// TestBulkComesLast covers rule 3: a bulk call gets room only if no other call
// waits, also if it came first or would fit.
func TestBulkComesLast(t *testing.T) {
	t.Run("behind a later call", func(t *testing.T) {
		b := newBudget(t, nil)
		b.Set(least, 0)
		bulk := wait(t, b, 3*mib, true)
		first := wait(t, b, 3*mib, false)
		second := wait(t, b, 3*mib, false)
		b.Set(0, 0)
		room := first.gets(t)
		still(t, b, 2, bulk, second)
		room.Return()
		room = second.gets(t)
		still(t, b, 1, bulk)
		room.Return()
		bulk.gets(t)
	})
	t.Run("a new one that would fit", func(t *testing.T) {
		b := newBudget(t, nil)
		held := fit(t, b, 3*mib, false)
		large := wait(t, b, 4*mib, false)
		bulk := wait(t, b, mib, true)
		still(t, b, 2, large, bulk)
		held.Return()
		large.gets(t)
		bulk.gets(t)
	})
	t.Run("a waiting one holds up no other call", func(t *testing.T) {
		b := newBudget(t, nil)
		held := fit(t, b, 3*mib, false)
		bulk := wait(t, b, 4*mib, true)
		small := fit(t, b, mib, false)
		still(t, b, 1, bulk)
		held.Return()
		bulk.gets(t)
		small.Return()
	})
}

// TestNobodyPassesTheFirst covers rule 3: a small call that would fit waits
// behind a large one that does not.
func TestNobodyPassesTheFirst(t *testing.T) {
	for _, bulk := range []bool{false, true} {
		t.Run(fmt.Sprintf("bulk %v", bulk), func(t *testing.T) {
			b := newBudget(t, nil)
			held := fit(t, b, 3*mib, false)
			large := wait(t, b, 4*mib, bulk)
			small := wait(t, b, mib, bulk)
			still(t, b, 2, large, small)

			// Looks at the line that do not help the first one help nobody.
			b.Set(0, mib)
			b.SetSpace(100 * mib)
			b.Stored(mib, 12*time.Second)
			still(t, b, 2, large, small)

			// One moment serves both: 4 MiB and 1 MiB are B.
			held.Return()
			large.gets(t)
			small.gets(t)
			noFit(t, b, 1, bulk)
		})
	}
}

// TestOneMomentServesSeveral covers rule 4: each of the moments looks at the
// whole line, and serves every call that fits, the bulk one last.
func TestOneMomentServesSeveral(t *testing.T) {
	for _, c := range []struct {
		name   string
		moment func(b *budget.Budget, held *budget.Room)
	}{
		{"Set", func(b *budget.Budget, held *budget.Room) { b.Set(0, 0) }},
		{"Stored", func(b *budget.Budget, held *budget.Room) { b.Stored(100*mib, time.Second) }},
		{"Return", func(b *budget.Budget, held *budget.Room) { held.Return() }},
		{"Spend", func(b *budget.Budget, held *budget.Room) { held.Spend(2*mib, 0) }},
	} {
		t.Run(c.name, func(t *testing.T) {
			b := newBudget(t, nil)
			held := fit(t, b, 3*mib, false)
			b.Set(2*mib, 0)
			bulk := wait(t, b, mib, true)
			first := wait(t, b, mib, false)
			second := wait(t, b, mib/2, false)
			still(t, b, 3, bulk, first, second)
			if c.name == "Set" {
				// 3 MiB stay in the room, so 2 MiB are left for the three.
				bulk.cancel()
				bulk.fails(t, context.Canceled)
				bulk = wait(t, b, mib/2, true)
			}
			c.moment(b, held)
			first.gets(t)
			second.gets(t)
			bulk.gets(t)
			still(t, b, 0)
		})
	}
}

// TestStoredSetsTheLimit covers rule 7 with one table of steps. Each case first
// doubles B to start.
func TestStoredSetsTheLimit(t *testing.T) {
	type step struct {
		sent int64
		took time.Duration
		want int64
	}
	const gib = 1 << 30
	for _, c := range []struct {
		name  string
		dirty int64
		chunk uint32
		start int64
		steps []step
	}{
		{"a doubling at the edge, in 12 s", 256 * mib, mib, least, []step{
			{10*mib - 1, 12 * time.Second, 5 * mib},
			{10 * mib, 12 * time.Second, 10 * mib},
			{20*mib - 1, 12 * time.Second, 10 * mib},
			{20 * mib, 12 * time.Second, 20 * mib},
		}},
		{"a doubling at the edge, in 6 s", 256 * mib, mib, least, []step{
			{5*mib - 1, 6 * time.Second, 5 * mib},
			{5 * mib, 6*time.Second + 1, 5 * mib},
			{5 * mib, 6 * time.Second, 10 * mib},
		}},
		{"one doubling for each point", 256 * mib, mib, least, []step{
			{100 * mib, time.Millisecond, 10 * mib},
			{100 * mib, time.Millisecond, 20 * mib},
		}},
		{"no fall in 12 s", 256 * mib, mib, 40 * mib, []step{
			{1, 12 * time.Second, 40 * mib},
			{30 * mib, 12 * time.Second, 40 * mib},
			{80*mib - 1, 12 * time.Second, 40 * mib},
		}},
		{"just above 12 s", 256 * mib, mib, 40 * mib, []step{
			// 30 MiB less a part of one byte, rounded down.
			{30 * mib, 12*time.Second + 1, 30*mib - 1},
		}},
		{"a fall", 256 * mib, mib, 40 * mib, []step{
			{40 * mib, 24 * time.Second, 20 * mib},
			{20 * mib, 36 * time.Second, 20 * mib / 3},
		}},
		{"more than 12 s, and still more than B", 256 * mib, mib, 40 * mib, []step{
			{100 * mib, 13 * time.Second, 100 * mib * 12 / 13},
		}},
		{"the lower bound", 256 * mib, mib, 40 * mib, []step{
			{mib, time.Minute, 5 * mib},
			{1, time.Hour, 5 * mib},
		}},
		{"the upper bound", 256 * mib, mib, 80 * mib, []step{
			{gib, time.Second, 128 * mib},
			{gib, time.Second, 128 * mib},
			{gib, 13 * time.Second, 128 * mib},
		}},
		{"the upper bound after a slow point", 256 * mib, mib, least, []step{
			{gib, 13 * time.Second, 128 * mib},
		}},
		{"half of an odd --max-dirty", 10*mib + 3, mib, least, []step{
			{gib, time.Second, 5*mib + 1},
		}},
		{"both bounds in one", 10 * mib, mib, least, []step{
			{gib, time.Second, 5 * mib},
			{1, time.Minute, 5 * mib},
		}},
		{"chunks of 16 MiB", 256 * mib, 16 * mib, 35 * mib, []step{
			{70 * mib, 12 * time.Second, 70 * mib},
			{mib, time.Minute, 35 * mib},
		}},
		{"numbers that are not above 0", 256 * mib, mib, 40 * mib, []step{
			{0, time.Second, 40 * mib},
			{0, time.Minute, 40 * mib},
			{-1, time.Second, 40 * mib},
			{-1, time.Minute, 40 * mib},
			{gib, 0, 40 * mib},
			{gib, -1, 40 * mib},
			{0, 0, 40 * mib},
			{-1, -1, 40 * mib},
			{math.MinInt64, math.MinInt64, 40 * mib},
			{math.MinInt64, time.Minute, 40 * mib},
			{gib, math.MinInt64, 40 * mib},
		}},
		{"the largest sent", 256 * mib, mib, 20 * mib, []step{
			{math.MaxInt64, 1, 40 * mib},
			{math.MaxInt64, 12 * time.Second, 80 * mib},
			{math.MaxInt64, 12*time.Second + 1, 128 * mib},
		}},
		{"the largest took", 256 * mib, mib, 40 * mib, []step{
			{40 * mib, math.MaxInt64, 5 * mib},
			{math.MaxInt64, math.MaxInt64, 128 * mib},
			{1, math.MaxInt64, 5 * mib},
		}},
		{"products above 64 bits", 64 * gib, mib, least, []step{
			{math.MaxInt64, math.MaxInt64, 12_000_000_000},
			{gib, 24 * time.Second, gib / 2},
			{4 * gib, 24 * time.Second, 2 * gib},
			{4*gib - 1, 12 * time.Second, 2 * gib},
			{4 * gib, 12 * time.Second, 4 * gib},
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			b := newBudgetOf(t, budget.Config{MaxDirty: c.dirty, MaxChunk: c.chunk})
			grow(t, b, c.start)
			for i, s := range c.steps {
				b.Stored(s.sent, s.took)
				if got := b.Limit(); got != s.want {
					t.Fatalf("step %d: Limit() = %d after Stored(%d, %d ns), want %d", i, got, s.sent, int64(s.took), s.want)
				}
			}
		})
	}
}

// TestStoredAgainstExactNumbers covers rule 7: many random points, against the
// same rule with numbers that cannot overflow.
func TestStoredAgainstExactNumbers(t *testing.T) {
	const seed = 6808
	const twelve = int64(12 * time.Second)
	const dirty = int64(64 << 30)
	rng := rand.New(rand.NewSource(seed))
	b := newBudgetOf(t, budget.Config{MaxDirty: dirty, MaxChunk: mib})
	want := least
	for i := range 20000 {
		sent := rng.Int63() >> rng.Intn(63)
		took := rng.Int63() >> rng.Intn(63)
		if rng.Intn(2) == 0 {
			// Most points are near the edge of 12 s, and about as large as B.
			sent = 1 + rng.Int63n(4*want)
			took = 1 + rng.Int63n(2*twelve)
		}
		if sent > 0 && took > 0 {
			x := new(big.Int).Mul(big.NewInt(sent), big.NewInt(twelve))
			x.Quo(x, big.NewInt(took))
			if took > twelve {
				want = dirty / 2
				if x.Cmp(big.NewInt(want)) < 0 {
					want = x.Int64()
				}
			} else if x.Cmp(big.NewInt(2*want)) >= 0 {
				want *= 2
			}
			want = max(least, min(want, dirty/2))
		}
		b.Stored(sent, time.Duration(took))
		if got := b.Limit(); got != want {
			t.Fatalf("seed %d, point %d: Limit() = %d after Stored(%d, %d ns), want %d", seed, i, got, sent, took, want)
		}
	}
}

// TestSteadyRate covers the table of ADR 0068 §8: B at a steady upload rate,
// with full sets that do not compress.
func TestSteadyRate(t *testing.T) {
	for _, c := range []struct {
		name string
		rate int64
		want []int64
	}{
		{"100 Mbit/s", 12_500_000, []int64{10 * mib, 20 * mib, 40 * mib, 80 * mib, 80 * mib, 80 * mib, 80 * mib}},
		{"10 Mbit/s", 1_250_000, []int64{10 * mib, 10 * mib, 10 * mib, 10 * mib}},
	} {
		t.Run(c.name, func(t *testing.T) {
			b := newBudget(t, nil)
			limit(t, b, 5*mib)
			for i, want := range c.want {
				full := b.Limit()
				b.Stored(full, time.Duration(full*int64(time.Second)/c.rate))
				if got := b.Limit(); got != want {
					t.Fatalf("after point %d: Limit() = %d, want %d", i+1, got, want)
				}
			}
		})
	}
}

// TestFallKeepsTheRooms covers rule 9: if B falls, a room keeps its size, and
// new calls wait until they fit in the new B.
func TestFallKeepsTheRooms(t *testing.T) {
	b := newBudget(t, nil)
	grow(t, b, 40*mib)
	room := fit(t, b, 30*mib, false)
	b.Stored(10*mib, 24*time.Second)
	limit(t, b, 5*mib)
	if got := room.Size(); got != 30*mib {
		t.Fatalf("Size() = %d after a fall of B, want %d", got, 30*mib)
	}
	c := wait(t, b, 1, false)
	still(t, b, 1, c)
	room.Return()
	c.gets(t).Return()
	b.Set(1, 0)
	free(t, b, least-1)
}

// TestEndedBefore covers rule 5: a ctx that has ended gives its error, also if
// there is room, and takes none.
func TestEndedBefore(t *testing.T) {
	var waits atomic.Int64
	b := newBudget(t, func() { waits.Add(1) })
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	late, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Hour))
	defer cancel()
	for _, full := range []bool{false, true} {
		if full {
			b.Set(least, 0)
		}
		for _, ctx := range []context.Context{canceled, late} {
			for _, bulk := range []bool{false, true} {
				beginWith(t, ctx, b, least, bulk).fails(t, ctx.Err())
			}
		}
	}
	if got := b.Waiting(); got != 0 {
		t.Errorf("Waiting() = %d, want 0", got)
	}
	b.Set(0, 0)
	fit(t, b, least, false)
	if got := waits.Load(); got != 0 {
		t.Errorf("Waits ran %d times, want 0", got)
	}
}

// TestEndedWhileWaiting covers rule 5: a call that gives up leaves the line and
// takes no room.
func TestEndedWhileWaiting(t *testing.T) {
	b := newBudget(t, nil)
	for _, bulk := range []bool{false, true} {
		held := fit(t, b, least, false)
		noFit(t, b, least, bulk)

		ctx, cancel := context.WithTimeout(context.Background(), time.Millisecond)
		beginWith(t, ctx, b, 1, bulk).fails(t, context.DeadlineExceeded)
		cancel()

		held.Return()
		if got := b.Waiting(); got != 0 {
			t.Fatalf("Waiting() = %d, want 0", got)
		}
		fit(t, b, least, false).Return()
	}
}

// TestEndedAsRoomIsGiven covers rule 5: if ctx ends just as room is given, the
// call has the room or the error, and no room is lost. The next in the line
// gets it.
func TestEndedAsRoomIsGiven(t *testing.T) {
	b := newBudget(t, nil)
	var rooms, ends int
	for i := range 1000 {
		held := fit(t, b, least, false)
		first := wait(t, b, least, false)
		second := wait(t, b, least, i%2 == 0)

		ready := make(chan struct{})
		canceled := make(chan struct{})
		go func() {
			defer close(canceled)
			<-ready
			for range i % 5 {
				runtime.Gosched()
			}
			first.cancel()
		}()
		close(ready)
		for range i % 3 {
			runtime.Gosched()
		}
		held.Return()
		<-canceled

		switch r := first.result(t); {
		case r.err == nil && r.room != nil:
			rooms++
			if got := r.room.Size(); got != least {
				t.Fatalf("round %d: Size() = %d, want %d", i, got, least)
			}
			r.room.Return()
		case r.room == nil && errors.Is(r.err, context.Canceled):
			ends++
		default:
			t.Fatalf("round %d: Take = room %v, error %v, want exactly one of them", i, r.room != nil, r.err)
		}
		second.gets(t).Return()
		if got := b.Waiting(); got != 0 {
			t.Fatalf("round %d: Waiting() = %d, want 0", i, got)
		}
		fit(t, b, least, false).Return()
	}
	t.Logf("%d calls got the room, %d got the error", rooms, ends)
}

// TestFirstGivesUp covers rule 4: when a call leaves the line, the next ones get
// the room that fits them.
func TestFirstGivesUp(t *testing.T) {
	t.Run("the same class", func(t *testing.T) {
		b := newBudget(t, nil)
		fit(t, b, 3*mib, false)
		large := wait(t, b, 4*mib, false)
		one := wait(t, b, mib, false)
		two := wait(t, b, mib, false)
		three := wait(t, b, mib, false)
		still(t, b, 4, large, one, two, three)
		large.cancel()
		large.fails(t, context.Canceled)
		one.gets(t)
		two.gets(t)
		still(t, b, 1, three)
	})
	t.Run("a bulk call behind it", func(t *testing.T) {
		b := newBudget(t, nil)
		fit(t, b, 3*mib, false)
		large := wait(t, b, 4*mib, false)
		bulk := wait(t, b, 2*mib, true)
		still(t, b, 2, large, bulk)
		large.cancel()
		large.fails(t, context.Canceled)
		bulk.gets(t)
	})
	t.Run("one in the middle", func(t *testing.T) {
		b := newBudget(t, nil)
		held := fit(t, b, 3*mib, false)
		first := wait(t, b, 3*mib, false)
		middle := wait(t, b, 3*mib, false)
		last := wait(t, b, 2*mib, false)
		middle.cancel()
		middle.fails(t, context.Canceled)
		still(t, b, 2, first, last)
		held.Return()
		first.gets(t)
		last.gets(t)
	})
}

// TestRoomEndsOnce covers rule 8, and the contracts of Size, Return and Spend.
// Another room of 1 MiB is out all the time, so that a room that is given back
// twice shows as free room.
func TestRoomEndsOnce(t *testing.T) {
	for _, c := range []struct {
		name string
		end  func(r *budget.Room)
		free int64
	}{
		{"Return", func(r *budget.Room) { r.Return() }, 4 * mib},
		{"Return twice", func(r *budget.Room) { r.Return(); r.Return() }, 4 * mib},
		{"Spend", func(r *budget.Room) { r.Spend(mib, 0) }, 3 * mib},
		{"Return after Spend", func(r *budget.Room) { r.Spend(mib, 0); r.Return() }, 3 * mib},
		{"Spend after Return", func(r *budget.Room) { r.Return(); r.Spend(2*mib, 0) }, 2 * mib},
		{"Spend twice", func(r *budget.Room) { r.Spend(mib, 0); r.Spend(3*mib, 0) }, mib},
		{"Spend of the sealed set", func(r *budget.Room) { r.Return(); r.Spend(0, 7*mib) }, 2 * mib},
	} {
		t.Run(c.name, func(t *testing.T) {
			b := newBudget(t, nil)
			other := fit(t, b, mib, false)
			room := fit(t, b, 2*mib, false)
			c.end(room)
			if got := room.Size(); got != 0 {
				t.Errorf("Size() = %d, want 0", got)
			}
			if got := other.Size(); got != mib {
				t.Errorf("Size() of the other room = %d, want %d", got, mib)
			}
			free(t, b, c.free)
		})
	}
}

// TestSpendIsOneStep covers the contract of Spend: a call that fits only between
// its two parts stays in the line.
func TestSpendIsOneStep(t *testing.T) {
	for _, c := range []struct {
		name         string
		size         int64
		live, sealed int64
		need         int64
	}{
		{"within B", 4 * mib, 4 * mib, 0, 3 * mib},
		{"above B, into the live set", mib, mib, 0, least + 1},
		{"above B, into the sealed set", mib, 0, mib, least + 1},
	} {
		t.Run(c.name, func(t *testing.T) {
			b := newBudget(t, nil)
			for range 20 {
				room := fit(t, b, c.size, false)
				waiting := wait(t, b, c.need, false)
				room.Spend(c.live, c.sealed)
				still(t, b, 1, waiting)
				b.Set(0, 0)
				waiting.gets(t).Return()
			}
		})
	}
}

// TestAmounts covers the contract of Amounts: the charge of both sets and the sum of all rooms. A call
// that waits has no room, and a room that has ended counts no more.
func TestAmounts(t *testing.T) {
	b := newBudget(t, nil)
	check := func(when string, live, sealed, rooms int64) {
		t.Helper()
		if l, s, r := b.Amounts(); l != live || s != sealed || r != rooms {
			t.Fatalf("Amounts() = %d, %d, %d %s, want %d, %d, %d (ADR 0068 §13)", l, s, r, when, live, sealed, rooms)
		}
	}
	check("on a new budget", 0, 0, 0)
	b.Set(mib, 2*mib)
	check("after Set", mib, 2*mib, 0)
	first := fit(t, b, mib, false)
	second := fit(t, b, 2*mib, true)
	check("after two Takes", mib, 2*mib, 3*mib)
	waiting := wait(t, b, 2*mib, false)
	check("while a call waits", mib, 2*mib, 3*mib)
	waiting.cancel()
	waiting.fails(t, context.Canceled)
	check("after that call gave up", mib, 2*mib, 3*mib)
	first.Return()
	check("after Return", mib, 2*mib, 2*mib)
	first.Return()
	check("after a second Return", mib, 2*mib, 2*mib)
	second.Spend(3*mib, 7)
	check("after Spend", 3*mib, 7, 0)
	second.Return()
	check("after Return of a spent room", 3*mib, 7, 0)
	b.Set(0, 0)
	check("after the last Set", 0, 0, 0)
}

// TestWaitsRunsOnceForEachWait covers rule 6.
func TestWaitsRunsOnceForEachWait(t *testing.T) {
	var waits atomic.Int64
	b := newBudget(t, func() { waits.Add(1) })
	check := func(want int64) {
		t.Helper()
		if got := waits.Load(); got != want {
			t.Fatalf("Waits ran %d times, want %d", got, want)
		}
	}

	held := fit(t, b, 3*mib, false)
	fit(t, b, mib, true).Return()
	check(0)

	// Many looks at the line are still one wait.
	c := wait(t, b, 4*mib, false)
	for i := range int64(20) {
		b.Set(0, i)
		b.SetSpace(100*mib + i)
	}
	still(t, b, 1, c)
	b.Set(0, 0)
	held.Return()
	room := c.gets(t)
	check(1)

	// A wait that ends with its ctx counts too, and so does a bulk one.
	noFit(t, b, 2*mib, false)
	check(2)
	noFit(t, b, 2*mib, true)
	check(3)
	room.Return()
	check(3)
}

// TestWaitsSeesItsCall covers rule 6: Waiting already counts the call, and Waits
// can call Set, which here makes the room that the call waits for.
func TestWaitsSeesItsCall(t *testing.T) {
	for _, bulk := range []bool{false, true} {
		t.Run(fmt.Sprintf("bulk %v", bulk), func(t *testing.T) {
			var b *budget.Budget
			var runs, waiting int
			var limit int64
			b = newBudget(t, func() {
				runs++
				waiting = b.Waiting()
				limit = b.Limit()
				b.Set(0, 0)
			})
			b.Set(least, 0)
			fit(t, b, mib, bulk)
			if runs != 1 || waiting != 1 || limit != least {
				t.Errorf("Waits ran %d times and saw Waiting() = %d, Limit() = %d, want 1, 1, %d", runs, waiting, limit, least)
			}
		})
	}
}

// TestWaitsRunsInTake covers rule 6: Waits runs on the goroutine of Take, so
// Take does not return before it, and no lock is held, so other goroutines can
// use the budget.
func TestWaitsRunsInTake(t *testing.T) {
	entered := make(chan struct{})
	release := make(chan struct{})
	b := newBudget(t, func() {
		close(entered)
		<-release
	})
	b.Set(least, 0)
	c := begin(t, b, mib, false)
	select {
	case <-entered:
	case <-time.After(bound):
		t.Fatal("Waits did not run")
	}

	used := make(chan int, 1)
	go func() {
		n := b.Waiting()
		b.Limit()
		b.Set(0, 0)
		used <- n
	}()
	select {
	case n := <-used:
		if n != 1 {
			t.Errorf("Waiting() = %d while Waits runs, want 1", n)
		}
	case <-time.After(bound):
		close(release)
		t.Fatal("the budget is locked while Waits runs")
	}

	// There is room now, but Waits has not returned.
	for range 200 {
		select {
		case <-c.done:
			close(release)
			t.Fatal("Take returned before Waits")
		default:
		}
		runtime.Gosched()
	}
	close(release)
	c.gets(t)
}

// TestSpace covers rule 2: the space bounds both sets and all rooms together,
// beside B and 2 x B.
func TestSpace(t *testing.T) {
	t.Run("below 2B", func(t *testing.T) {
		b := newBudget(t, nil)
		fit(t, b, mib, false)
		b.Set(mib, 3*mib)
		b.SetSpace(6 * mib)
		fit(t, b, mib, false).Return()
		noFit(t, b, mib+1, false)
		noFit(t, b, mib+1, true)

		c := wait(t, b, 2*mib, false)
		b.SetSpace(7*mib - 1)
		still(t, b, 1, c)
		b.SetSpace(7 * mib)
		c.gets(t)
	})
	t.Run("a need above B", func(t *testing.T) {
		b := newBudget(t, nil)
		b.SetSpace(7 * mib)
		fit(t, b, 7*mib, false).Return()
		c := wait(t, b, 7*mib+1, false)
		still(t, b, 1, c)
		b.Set(0, 0)
		still(t, b, 1, c)
		b.SetSpace(7*mib + 1)
		c.gets(t)
	})
	t.Run("none, and raised again", func(t *testing.T) {
		b := newBudget(t, nil)
		b.SetSpace(0)
		first := wait(t, b, 1, false)
		second := wait(t, b, least-1, false)
		still(t, b, 2, first, second)
		b.SetSpace(math.MaxInt64)
		first.gets(t)
		second.gets(t)
	})
	t.Run("less than what is out", func(t *testing.T) {
		b := newBudget(t, nil)
		room := fit(t, b, 4*mib, false)
		b.SetSpace(2 * mib)
		if got := room.Size(); got != 4*mib {
			t.Fatalf("Size() = %d after a fall of the space, want %d", got, 4*mib)
		}
		c := wait(t, b, mib, false)
		still(t, b, 1, c)
		room.Return()
		c.gets(t)
	})
	t.Run("B still holds", func(t *testing.T) {
		b := newBudget(t, nil)
		b.SetSpace(100 * mib)
		b.Set(1, 0)
		free(t, b, least-1)
	})
}

// ledger is what the goroutines of TestManyGoroutines know of the budget. Its
// sets are exact while mu is held. Its rooms are at most the true ones, since a
// room is added after Take and removed before Return or Spend.
type ledger struct {
	mu                  sync.Mutex
	live, sealed, rooms int64
}

// TestManyGoroutines covers rules 1, 2 and 5 under the race detector: the sums
// never go above the limits, and all calls end.
func TestManyGoroutines(t *testing.T) {
	for _, c := range []struct {
		name  string
		seed  int64
		dirty int64
		top   int64 // the largest B that the case can reach
		space int64
		large bool // some needs are above B
		moves bool // B moves
	}{
		{"a fixed B", 1, 256 * mib, least, math.MaxInt64, false, false},
		{"with needs above B, and a space", 2, 256 * mib, least, 8 * mib, true, false},
		{"B that moves", 3, 20 * mib, 10 * mib, math.MaxInt64, false, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			const workers = 32
			const rounds = 150
			var waits atomic.Int64
			b := newBudgetOf(t, budget.Config{MaxDirty: c.dirty, MaxChunk: mib, Waits: func() { waits.Add(1) }})
			b.SetSpace(c.space)
			base, cancel := context.WithCancel(context.Background())
			defer cancel()

			wrong := make(chan string, 1)
			report := func(format string, args ...any) {
				select {
				case wrong <- fmt.Sprintf(format, args...):
				default:
				}
			}

			var l ledger
			work := func(rng *rand.Rand) {
				need := 1 + rng.Int63n(least)
				if c.large && rng.Intn(20) == 0 {
					need = least + 1 + rng.Int63n(3*mib)
				}
				ctx, end := base, func() {}
				limited := rng.Intn(4) == 0
				if limited {
					var stop context.CancelFunc
					ctx, stop = context.WithTimeout(base, time.Duration(rng.Intn(100))*time.Microsecond)
					end = stop
				}
				defer end()

				room, err := b.Take(ctx, need, rng.Intn(3) == 0)
				if err != nil {
					if room != nil || !limited || !errors.Is(err, context.DeadlineExceeded) {
						report("Take(%d) = room %v, error %v, ctx with a limit %v", need, room != nil, err, limited)
					}
					return
				}
				if room == nil || room.Size() != need {
					report("Take(%d) returned no error and not its room", need)
					return
				}

				l.mu.Lock()
				l.rooms += need
				all := l.live + l.sealed + l.rooms
				switch {
				case need > least:
					if all != need {
						report("a need of %d above B got room beside %d bytes", need, all-need)
					}
				case l.live+l.rooms > c.top:
					report("the live set %d and the rooms %d are above B = %d", l.live, l.rooms, c.top)
				case all > 2*c.top:
					report("both sets and the rooms are %d, above 2B = %d", all, 2*c.top)
				}
				if all > c.space {
					report("both sets and the rooms are %d, above the space %d", all, c.space)
				}
				l.mu.Unlock()

				runtime.Gosched()

				l.mu.Lock()
				defer l.mu.Unlock()
				l.rooms -= need
				if rng.Intn(2) == 0 {
					l.live += rng.Int63n(min(need, least) + 1)
					room.Spend(l.live, l.sealed)
				} else {
					room.Return()
				}
			}

			var wg sync.WaitGroup
			for w := range workers {
				wg.Add(1)
				go func() {
					defer wg.Done()
					rng := rand.New(rand.NewSource(c.seed*1000 + int64(w)))
					for range rounds {
						work(rng)
					}
				}()
			}

			// The points: seal the live set, and then store the sealed one.
			stop := make(chan struct{})
			stored := make(chan struct{})
			go func() {
				defer close(stored)
				rng := rand.New(rand.NewSource(c.seed*1000 + workers))
				for {
					select {
					case <-stop:
						return
					default:
					}
					l.mu.Lock()
					if l.sealed == 0 {
						l.live, l.sealed = 0, l.live
					} else {
						l.sealed = 0
					}
					b.Set(l.live, l.sealed)
					l.mu.Unlock()
					if c.moves {
						b.Stored(1+rng.Int63n(40*mib), time.Duration(1+rng.Int63n(int64(20*time.Second))))
					}
					runtime.Gosched()
				}
			}()

			ended := make(chan struct{})
			go func() {
				defer close(ended)
				wg.Wait()
				close(stop)
				<-stored
			}()
			select {
			case <-ended:
			case <-time.After(3 * bound):
				t.Fatalf("seed %d: the calls did not end, Waiting() = %d", c.seed, b.Waiting())
			}
			select {
			case s := <-wrong:
				t.Fatalf("seed %d: %s", c.seed, s)
			default:
			}
			t.Logf("seed %d: %d of %d calls waited", c.seed, waits.Load(), workers*rounds)

			// Nothing is left behind.
			if got := b.Waiting(); got != 0 {
				t.Errorf("seed %d: Waiting() = %d, want 0", c.seed, got)
			}
			b.Set(0, 0)
			fit(t, b, 1, false).Return()
			fit(t, b, b.Limit(), false).Return()
		})
	}
}
