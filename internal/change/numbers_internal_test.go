package change

// The inode numbers for new objects (ADR 0068 §13, and ADR 0065 §7 for the placer below).
// A directory whose own block is known gets the lowest free number of it first (ADR 0065
// §7, step 1). Many cases here use that.

import (
	"errors"
	"math/rand/v2"
	"slices"
	"sync"
	"testing"
	"time"

	"strata/internal/inode"
)

var numbersAll = inode.Mask{^uint64(0), ^uint64(0), ^uint64(0), ^uint64(0)}

// numbersCase is a numbers in a fixed case.
type numbersCase struct {
	t *testing.T
	*numbers
}

func numbersFor(t *testing.T, end inode.Number, most int) numbersCase {
	t.Helper()
	u, err := newNumbers(end, most)
	if err != nil || u == nil {
		t.Fatalf("newNumbers(%d, %d) = %p, %v, want numbers and nil (ADR 0068 §13)", end, most, u, err)
	}
	return numbersCase{t, u}
}

// teach learns blocks in which every record is free, and says for how many free was called.
func (u numbersCase) teach(blocks ...uint64) int {
	calls := 0
	for _, b := range blocks {
		u.learn(b, func() inode.Mask {
			calls++
			return numbersAll
		})
	}
	return calls
}

// takes gives the next numbers for d.
func (u numbersCase) takes(d inode.Number, count int) []inode.Number {
	u.t.Helper()
	var s []inode.Number
	for range count {
		n, err := u.take(d)
		if err != nil {
			u.t.Fatalf("take(%d) = %d, %v, want a number (ADR 0068 §13)", d, n, err)
		}
		if slices.Contains(s, n) {
			u.t.Fatalf("take(%d) = %d, and a call holds that number (ADR 0068 §13)", d, n)
		}
		s = append(s, n)
	}
	return s
}

// gives checks the next number for d.
func (u numbersCase) gives(d, want inode.Number) {
	u.t.Helper()
	if n, err := u.take(d); err != nil || n != want {
		u.t.Fatalf("take(%d) = %d, %v, want %d (ADR 0068 §13, ADR 0065 §7)", d, n, err, want)
	}
}

func (u numbersCase) fails(d inode.Number, want error) {
	u.t.Helper()
	if n, err := u.take(d); n != 0 || !errors.Is(err, want) {
		u.t.Fatalf("take(%d) = %d, %v, want 0, %v (ADR 0068 §13)", d, n, err, want)
	}
}

func (u numbersCase) avoided(want bool, list ...inode.Number) {
	u.t.Helper()
	for _, n := range list {
		if got := u.isAvoided(n); got != want {
			u.t.Fatalf("isAvoided(%d) = %v, want %v (ADR 0068 §13)", n, got, want)
		}
	}
}

// TestNewNumbers: the error is that of inode.NewPlacer, and a new filesystem begins at 256.
func TestNewNumbers(t *testing.T) {
	for _, end := range []inode.Number{0, 255, 257, inode.MaxNumber + 257} {
		if _, err := newNumbers(end, 10); !errors.Is(err, inode.ErrInvalid) {
			t.Errorf("newNumbers(%d, 10) = %v, want %v (ADR 0065 §12)", end, err, inode.ErrInvalid)
		}
	}
	numbersFor(t, 256, 10).gives(1, 256)
}

// TestNumbersHeld: no number that a running call holds is learned as free.
func TestNumbersHeld(t *testing.T) {
	u := numbersFor(t, 512, 10)
	u.teach(0)
	u.gives(1, 2)
	u.forget(0, 1)
	u.teach(0)
	if s := u.takes(1, 300); slices.Contains(s, 2) || s[0] != 3 {
		t.Fatalf("take gave %d while a call holds 2, want 3 first and never 2 (ADR 0068 §13)", s)
	}
	u.undo(2, 1)
	u.gives(1, 2)

	u.use(2)
	if s := u.takes(1, 300); slices.Contains(s, 2) {
		t.Errorf("take gave 2 after use(2) (ADR 0068 §13)")
	}
}

// TestNumbersLearnAsksOnlyForAnUnknownBlock covers free of learn.
func TestNumbersLearnAsksOnlyForAnUnknownBlock(t *testing.T) {
	u := numbersFor(t, 512, 10)
	u.gives(1, 512) // it begins block 2
	for _, tc := range []struct {
		what  string
		block uint64
		want  int
	}{
		{"an unknown block", 0, 1},
		{"a block that was learned", 0, 0},
		{"a block that take began", 2, 0},
	} {
		if got := u.teach(tc.block); got != tc.want {
			t.Errorf("learn of %s called free %d times, want %d (ADR 0068 §13)", tc.what, got, tc.want)
		}
	}
	u.forget(0, 1)
	if got := u.teach(0); got != 1 {
		t.Errorf("learn of a forgotten block called free %d times, want 1 (ADR 0068 §13)", got)
	}
}

// TestNumbersAvoided: no way brings an avoided number back.
func TestNumbersAvoided(t *testing.T) {
	never := func(t *testing.T, u numbersCase, n inode.Number) {
		t.Helper()
		u.avoided(true, n)
		if s := u.takes(1, 300); slices.Contains(s, n) || !slices.Contains(s, n+1) {
			t.Fatalf("take gave %d, want %d and never %d, which is avoided (ADR 0068 §13)", s, n+1, n)
		}
	}
	t.Run("learn", func(t *testing.T) {
		u := numbersFor(t, 512, 10)
		u.teach(0)
		u.avoid(5, 512)
		if got := u.teach(0); got != 1 {
			t.Errorf("learn after avoid called free %d times, want 1: avoid forgets the block (ADR 0068 §13)", got)
		}
		never(t, u, 5)
	})
	t.Run("undo in a forgotten block", func(t *testing.T) {
		u := numbersFor(t, 512, 10)
		u.teach(0)
		u.gives(1, 2)
		u.avoid(2, 512)
		u.undo(2, 1)
		u.teach(0)
		never(t, u, 2)
	})
	t.Run("undo in a known block", func(t *testing.T) {
		u := numbersFor(t, 512, 10)
		u.teach(0)
		u.gives(1, 2)
		u.avoid(2, 512)
		u.teach(0)
		u.undo(2, 1)
		never(t, u, 2)
	})
	t.Run("give", func(t *testing.T) {
		u := numbersFor(t, 512, 10)
		u.teach(0)
		u.gives(1, 2)
		u.use(2)
		u.avoid(2, 512)
		u.teach(0)
		u.give(2, 1)
		never(t, u, 2)
	})
	t.Run("growth", func(t *testing.T) {
		u := numbersFor(t, 512, 10)
		u.avoid(520, 512) // in the first block that directory 1 begins, and
		u.avoid(800, 512) // in the second one, after its first 32 numbers
		s := u.takes(1, 200)
		for _, n := range []inode.Number{520, 800} {
			if slices.Contains(s, n) || !slices.Contains(s, n+1) {
				t.Errorf("take gave %d, want %d and never %d, which is avoided (ADR 0068 §13)", s, n+1, n)
			}
		}
	})
	t.Run("a second time", func(t *testing.T) {
		u := numbersFor(t, 512, 2)
		u.avoid(5, 512)
		u.teach(0)
		u.avoid(5, 512)
		u.avoid(5, 512)
		if got := u.teach(0); got != 0 {
			t.Errorf("learn called free %d times, want 0: avoid of an avoided number does nothing (ADR 0068 §13)", got)
		}
		u.avoid(6, 512) // the second number of two, so the list is not over its length
		u.avoided(true, 5, 6)
		u.avoided(false, 4, 7, 511)
	})
}

// TestNumbersGiveOfAHeldNumber: a number that a call holds does not come back by give.
func TestNumbersGiveOfAHeldNumber(t *testing.T) {
	u := numbersFor(t, 512, 10)
	u.teach(0)
	u.gives(1, 2)
	u.give(2, 1)
	u.gives(1, 3)
	u.use(3)
	u.give(3, 1)
	u.gives(1, 3)
}

// TestNumbersUndoOfANumberThatNoCallHolds: after use, a number belongs to an object, so an
// undo that comes too late must not offer it again. Block 0 is known and has free records
// all the time, so directory 1 would get such a number at once.
func TestNumbersUndoOfANumberThatNoCallHolds(t *testing.T) {
	u := numbersFor(t, 512, 10)
	u.teach(0)
	u.gives(1, 2)
	u.use(2)
	u.undo(2, 1)
	u.gives(1, 3) // and not 2

	u.undo(3, 1)
	u.gives(1, 3) // another call takes it anew
	u.use(3)
	u.undo(3, 1)  // the first call again
	u.gives(1, 4) // and not 2 or 3
}

// closed checks what holds from the third avoid of two on, and returns the start.
func (u numbersCase) closed(above ...inode.Number) inode.Number {
	u.t.Helper()
	u.avoided(true, above...)
	start := u.takes(1, 1)[0] // the first number of a placer that knows no block (ADR 0065 §7)
	if start%256 != 0 {
		u.t.Fatalf("the first number after the list was full is %d, want a multiple of 256 (ADR 0068 §13)", start)
	}
	for _, n := range above {
		if start <= n {
			u.t.Fatalf("the first number after the list was full is %d, want one above %d (ADR 0068 §13)", start, n)
		}
	}
	u.avoided(true, 2, 255, start-1)
	u.avoided(false, start, start+1)
	return start
}

// TestNumbersFullList: after the list is full, no number below the start is given out.
func TestNumbersFullList(t *testing.T) {
	// fill has an inode file of 12 blocks, and a list of two that is at its length.
	fill := func(t *testing.T) numbersCase {
		u := numbersFor(t, 3072, 2)
		u.avoid(300, 3072)
		u.avoid(301, 3072)
		u.avoided(false, 2, 299, 302, 3071)
		return u
	}
	for _, tc := range []struct {
		what    string
		n, past inode.Number
	}{
		{"past is the highest", 302, 4096},
		{"past is not a multiple of 256", 302, 4097},
		{"n is the highest", 5000, 3072},
		{"n is the last of its block", 5119, 3072},
	} {
		t.Run(tc.what, func(t *testing.T) {
			u := fill(t)
			u.avoid(tc.n, tc.past)
			u.closed(tc.n, tc.past-1)
		})
	}
	t.Run("a held number is the highest", func(t *testing.T) {
		u := fill(t)
		u.teach(11)
		u.gives(2900, 2816) // directory 2900 is in block 11 too
		u.avoid(302, 512)
		u.closed(302, 2816)
	})
	t.Run("a call holds n", func(t *testing.T) {
		u := fill(t)
		u.teach(11)
		u.gives(2900, 2816)
		u.avoid(2816, 512)
		start := u.closed(2816)
		u.undo(2816, 2900)
		for _, n := range u.takes(2900, 300) {
			if n < start {
				t.Fatalf("take gave %d after its undo, want none below %d (ADR 0068 §13)", n, start)
			}
		}
	})
	t.Run("a listed number above the start", func(t *testing.T) {
		u := numbersFor(t, 512, 2)
		u.avoid(1030, 512)
		u.avoid(5, 512)
		u.avoid(6, 1024)
		u.avoided(true, 5, 6, 1030)
		if s := u.takes(1, 30); slices.Contains(s, 1030) || s[0] < 1024 {
			t.Errorf("take gave %d, want none below 1024 and never 1030, which is on the list (ADR 0068 §13)", s)
		}
	})
	t.Run("learn and give do nothing", func(t *testing.T) {
		u := fill(t)
		u.avoid(302, 3072)
		start := u.closed(302, 3071)
		u.use(start)
		u.give(start, 1)
		u.give(700, 1)
		own := uint64(start) / 256
		if got := u.teach(0, 1, 2, 11, own); got != 0 {
			t.Errorf("learn called free %d times after the list was full, want 0 (ADR 0068 §13)", got)
		}
		for _, d := range []inode.Number{1, 300, start} {
			for _, n := range u.takes(d, 300) {
				if n <= start {
					t.Fatalf("take(%d) = %d after learn and give, want one above %d (ADR 0068 §13)", d, n, start)
				}
			}
		}
		u.forget(own, own+1)
		if got := u.teach(own); got != 0 {
			t.Errorf("learn of a forgotten block called free %d times after the list was full, want 0 (ADR 0068 §13)", got)
		}
		for _, n := range u.takes(start, 300) {
			if uint64(n)/256 == own {
				t.Fatalf("take(%d) = %d in a forgotten block that nobody can learn (ADR 0068 §13)", start, n)
			}
		}
	})
	t.Run("a number below the start again", func(t *testing.T) {
		u := fill(t)
		u.avoid(302, 3072)
		start := u.closed(302, 3071)
		for _, n := range []inode.Number{302, 300, 2, 700, start - 1} {
			u.avoid(n, 1<<20)
			if got := u.takes(1, 1)[0]; got/256 != start/256 {
				t.Fatalf("take after avoid(%d) = %d, want one in the block of %d: %d was avoided before (ADR 0068 §13)", n, got, start, n)
			}
		}
	})
	t.Run("the number that was just taken", func(t *testing.T) {
		u := fill(t)
		u.avoid(302, 3072)
		first := u.closed(302, 3071)
		second := u.takes(1, 1)[0]
		u.avoid(second, 3072)
		u.closed(first, second)
	})
}

// TestNumbersNoGrowthOutlivesThePlacer: a full list makes a new placer, and it must not grow
// either (ADR 0068 §13).
func TestNumbersNoGrowthOutlivesThePlacer(t *testing.T) {
	u := numbersFor(t, 512, 2)
	u.teach(0)
	u.noGrowth(512)
	u.gives(1, 2)
	u.avoid(10, 512)
	u.avoid(11, 512)
	u.teach(0)
	u.gives(1, 3)
	u.avoid(12, 512)
	u.fails(1, inode.ErrNoGrowth)
	u.avoid(5000, 512) // above the start, so there is another placer
	u.fails(1, inode.ErrNoGrowth)

	u = numbersFor(t, 512, 2)
	for n := range inode.Number(3) {
		u.avoid(10+n, 1024)
	}
	u.closed(12, 1023)
	u.noGrowth(512)
	u.fails(1, inode.ErrNoGrowth)
}

// TestNumbersAtTheLastNumber: the start is never above MaxNumber + 1 (ADR 0068 §13).
func TestNumbersAtTheLastNumber(t *testing.T) {
	for _, tc := range []struct{ n, past inode.Number }{
		{inode.MaxNumber, 512},
		{inode.MaxNumber - 10, 512},
		{12, inode.MaxNumber + 1},
		{12, inode.MaxNumber + 2},
	} {
		u := numbersFor(t, 512, 2)
		u.teach(0)
		u.avoid(10, 512)
		u.avoid(11, 512)
		u.avoid(tc.n, tc.past)
		u.avoided(true, tc.n, 2, inode.MaxNumber)
		u.fails(1, inode.ErrFull)
	}
}

// TestNumbersForget: nothing in a lost place is offered before it is learned again (ADR 0068 §13).
func TestNumbersForget(t *testing.T) {
	// three has the blocks 1, 3 and 5. The take of 1280 began the last one.
	three := func(t *testing.T) numbersCase {
		u := numbersFor(t, 1280, 10)
		u.gives(1, 1280)
		u.teach(1, 3)
		return u
	}
	none := func(t *testing.T, s []inode.Number, blocks ...uint64) {
		t.Helper()
		for _, n := range s {
			if slices.Contains(blocks, uint64(n)/256) {
				t.Fatalf("take gave %d in block %d, which is forgotten (ADR 0068 §13)", n, n/256)
			}
		}
	}
	t.Run("a range", func(t *testing.T) {
		u := three(t)
		u.forget(3, 1<<20)
		u.gives(300, 256) // block 1 is before the range
		for _, d := range []inode.Number{1, 300, 800, 1400} {
			none(t, u.takes(d, 300), 3, 5)
		}
		if got := u.teach(3, 5); got != 2 {
			t.Errorf("learn of two forgotten blocks called free %d times, want 2 (ADR 0068 §13)", got)
		}
		u.gives(800, 768)
		u.gives(1400, 1281) // a call holds 1280
	})
	t.Run("the ends of a range", func(t *testing.T) {
		u := three(t)
		u.forget(2, 3)
		u.forget(4, 5)
		if got := u.teach(1, 3, 5); got != 0 {
			t.Errorf("learn called free %d times, want 0: no range had a known block (ADR 0068 §13)", got)
		}
		u.forget(3, 5)
		if got := u.teach(1, 5); got != 0 {
			t.Errorf("learn of the blocks 1 and 5 called free %d times, want 0: the range was 3 to before 5 (ADR 0068 §13)", got)
		}
		if got := u.teach(3); got != 1 {
			t.Errorf("learn of block 3 called free %d times, want 1 (ADR 0068 §13)", got)
		}
	})
	t.Run("undo after it", func(t *testing.T) {
		u := three(t)
		u.gives(800, 768)
		u.forget(3, 6)
		u.undo(768, 800)
		u.undo(1280, 1)
		none(t, u.takes(800, 300), 3, 5)
		none(t, u.takes(1400, 300), 3, 5)
		u.teach(3, 5)
		u.gives(800, 768)
		u.gives(1400, 1280)
	})
	t.Run("a long range", func(t *testing.T) {
		const known, calls, long = 1000, 100, 1_677_312
		u := numbersFor(t, 256*2_000_000, 10)
		for b := range uint64(known) {
			u.teach(b)
		}
		start := time.Now()
		for i := range uint64(calls) { // each has one known block, the last one
			u.forget(known-1-i, known-1-i+long)
		}
		if took := time.Since(start); took >= time.Second {
			t.Errorf("%d calls of forget with %d blocks took %v, want less than 1s (ADR 0068 §13)", calls, long, took)
		}
		for b := range uint64(known) {
			want := 0
			if b >= known-calls {
				want = 1
			}
			if got := u.teach(b); got != want {
				t.Fatalf("learn of block %d called free %d times, want %d (ADR 0068 §13)", b, got, want)
			}
		}
	})
}

// TestNumbersAgainstAModel makes random calls. The masks have a 1 also for numbers that are
// held or avoided, since learn takes those out itself (ADR 0068 §13).
func TestNumbersAgainstAModel(t *testing.T) {
	const most = 40
	dirs := []inode.Number{1, 300, 600, 900}
	for seed := range uint64(10) {
		rng := rand.New(rand.NewPCG(6, seed))
		u := numbersFor(t, 512, most)
		end := inode.Number(512)
		held := map[inode.Number]inode.Number{} // and for which directory
		used, avoided := map[inode.Number]bool{}, map[inode.Number]bool{}
		unknown := map[uint64]bool{0: true, 1: true}
		var order []inode.Number // all numbers that take gave

		for range 4000 {
			d := dirs[rng.IntN(len(dirs))]
			block := rng.Uint64N(uint64(end) / 256)
			var some inode.Number // one that take gave some time
			if len(order) > 0 {
				some = order[rng.IntN(len(order))]
			}
			from, isHeld := held[some]
			switch op := rng.IntN(20); {
			case op < 8:
				n, err := u.take(d)
				if err != nil {
					t.Fatalf("seed %d: take(%d) = %v (ADR 0068 §13)", seed, d, err)
				}
				if _, ok := held[n]; ok || used[n] || avoided[n] || unknown[uint64(n)/256] || n < 2 {
					t.Fatalf("seed %d: take(%d) = %d: held %v, used %v, avoided %v, its block is forgotten %v, want a free number (ADR 0068 §13)",
						seed, d, n, ok, used[n], avoided[n], unknown[uint64(n)/256])
				}
				held[n] = d
				order = append(order, n)
				end = max(end, (n/256+1)*256)
			case op < 11 && isHeld:
				u.use(some)
				delete(held, some)
				used[some] = true
			case op < 13 && isHeld:
				u.undo(some, from)
				delete(held, some)
			case op < 11 && used[some]:
				u.undo(some, d) // nothing, since no call holds it
			case op < 15 && (isHeld || used[some]):
				delete(used, some)
				u.give(some, d) // nothing if a call holds it, or if it is avoided
			case op == 15:
				u.forget(block, block+1)
				unknown[block] = true
			case op == 16 && len(avoided) < most-1 && rng.IntN(5) == 0:
				n := 2 + inode.Number(rng.Uint64N(uint64(end)+300))
				if some != 0 && rng.IntN(2) == 0 {
					n = some
				}
				if n >= end && n%256 == 0 {
					n++ // so each block that take begins gives its first number, and the test sees it
				}
				u.avoid(n, end)
				if !avoided[n] && n < end {
					unknown[uint64(n)/256] = true
				}
				avoided[n] = true
				u.numbersCheckAvoided(avoided)
			case op > 16:
				asked := false
				u.learn(block, func() inode.Mask {
					asked = true
					var m inode.Mask
					for i := range inode.Number(256) {
						if !used[inode.Number(block)*256+i] {
							m[i/64] |= 1 << (i % 64)
						}
					}
					return m
				})
				if asked != unknown[block] {
					t.Fatalf("seed %d: learn(%d) called free: %v, want %v (ADR 0068 §13)", seed, block, asked, unknown[block])
				}
				delete(unknown, block)
			}
		}
	}
}

func (u numbersCase) numbersCheckAvoided(avoided map[inode.Number]bool) {
	u.t.Helper()
	for n := range avoided {
		u.avoided(true, n)
		u.avoided(avoided[n+1], n+1)
	}
}

// TestNumbersAtTheSameTime: no number is held two times, whatever runs beside (ADR 0068 §13).
func TestNumbersAtTheSameTime(t *testing.T) {
	u := numbersFor(t, 1024, 1<<16)
	var mu sync.Mutex
	taken := map[inode.Number]bool{} // held or used. A call of u can wait for mu, and never the other way round
	learn := func(block uint64) {
		u.learn(block, func() inode.Mask {
			mu.Lock()
			defer mu.Unlock()
			var m inode.Mask
			for i := range inode.Number(256) {
				if !taken[inode.Number(block)*256+i] {
					m[i/64] |= 1 << (i % 64)
				}
			}
			return m
		})
	}
	for b := range uint64(4) {
		learn(b)
	}
	var wg sync.WaitGroup
	for g := range uint64(8) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			rng := rand.New(rand.NewPCG(7, g))
			d := inode.Number(1 + g%4*256)
			for range 1500 {
				n, err := u.take(d)
				if err != nil {
					t.Errorf("take(%d) = %v beside other calls (ADR 0068 §13)", d, err)
					return
				}
				mu.Lock()
				twice := taken[n]
				taken[n] = true
				mu.Unlock()
				if twice {
					t.Errorf("take(%d) = %d, which another call has (ADR 0068 §13)", d, n)
					return
				}
				switch rng.IntN(20) {
				case 0:
					block := rng.Uint64N(4)
					u.forget(block, block+1)
					learn(block)
				case 1:
					u.avoid(n, 1<<20)
					if !u.isAvoided(n) {
						t.Errorf("isAvoided(%d) = false after avoid (ADR 0068 §13)", n)
					}
				}
				if rng.IntN(2) == 0 {
					u.use(n)
					continue
				}
				mu.Lock()
				delete(taken, n)
				mu.Unlock()
				u.undo(n, d)
			}
		}()
	}
	wg.Wait()
}
