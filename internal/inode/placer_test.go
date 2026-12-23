package inode_test

// Tests 20, 21, 23 to 25 and 29 to 34 of ADR 0065 §15: which number a new object
// gets (§7), at the real limits. Test 22 is in placer_internal_test.go.

import (
	"errors"
	"fmt"
	"math"
	"math/rand/v2"
	"slices"
	"testing"

	"strata/internal/inode"
)

// topBlock is the number of blocks that the inode file can have.
const topBlock uint64 = 1 << 31

// placing is a Placer in a fixed case.
type placing struct {
	t *testing.T
	*inode.Placer
}

// newPlacing has an inode file of so many blocks.
func newPlacing(t *testing.T, blocks uint64) placing {
	t.Helper()
	p, err := inode.NewPlacer(number(blocks, 0))
	if err != nil || p == nil {
		t.Fatalf("NewPlacer(%d) = %p, %v, want a Placer and nil (ADR 0065 §12)", number(blocks, 0), p, err)
	}
	return placing{t, p}
}

// span has a 1 for the records from first to last.
func span(first, last int) inode.Mask {
	var m inode.Mask
	for i := first; i <= last; i++ {
		m[i/64] |= 1 << (i % 64)
	}
	return m
}

// numbers are those of the records from first to last of a block.
func numbers(index uint64, first, last int) []inode.Number {
	var s []inode.Number
	for i := first; i <= last; i++ {
		s = append(s, number(index, i))
	}
	return s
}

// takes checks the numbers that the next calls of Take give.
func (p placing) takes(dir inode.Number, want ...inode.Number) {
	p.t.Helper()
	for i, n := range want {
		if got, err := p.Take(dir); err != nil || got != n {
			p.t.Fatalf("Take %d of %d for directory %d = %d (record %d of block %d), %v, want %d (record %d of block %d) (ADR 0065 §7)", i+1,
				len(want), dir, got, got%256, got/256, err, n, n%256, n/256)
		}
	}
}

// fails checks that the next Take gives this error and no other.
func (p placing) fails(dir inode.Number, want error) {
	p.t.Helper()
	got, err := p.Take(dir)
	if got != 0 || err == nil {
		p.t.Fatalf("Take for directory %d = %d, %v, want 0, %v (ADR 0065 §12)", dir, got, err, want)
	}
	for _, e := range []error{inode.ErrInvalid, inode.ErrFull, inode.ErrNoGrowth} {
		if errors.Is(err, e) != (e == want) {
			p.t.Fatalf("Take for directory %d = %v, want %v and no other (ADR 0065 §12)", dir, err, want)
		}
	}
}

func (p placing) knows(want bool, blocks ...uint64) {
	p.t.Helper()
	for _, b := range blocks {
		if got := p.Knows(b); got != want {
			p.t.Errorf("Knows(%d) = %v, want %v (ADR 0065 §7)", b, got, want)
		}
	}
}

// placerCase is a fixed case that begins with a file of so many blocks.
type placerCase struct {
	what   string
	blocks uint64
	run    func(p placing)
}

func runPlacer(t *testing.T, cases []placerCase) {
	t.Helper()
	for _, tc := range cases {
		t.Run(tc.what, func(t *testing.T) { tc.run(newPlacing(t, tc.blocks)) })
	}
}

// TestPlacerFillsTheBlockOfTheDirectory covers test 20 of ADR 0065 §15.
func TestPlacerFillsTheBlockOfTheDirectory(t *testing.T) {
	p := newPlacing(t, 1)
	p.Learn(0, span(2, 255))
	p.takes(1, numbers(0, 2, 255)...)
	p.takes(1, 256)
}

// TestNewPlacer covers test 24 of ADR 0065 §15.
func TestNewPlacer(t *testing.T) {
	for _, end := range []inode.Number{256, 512, 1536, inode.MaxNumber - 255} {
		for _, dir := range []inode.Number{1, 2, 255, inode.MaxNumber} {
			if uint64(dir)/256 == uint64(end)/256 {
				continue // a directory in a block that does not exist yet
			}
			p := newPlacing(t, uint64(end)/256)
			p.takes(dir, end, end+1)
		}
	}
	for _, end := range []inode.Number{0, 1, 2, 255, 257, inode.MaxNumber, inode.MaxNumber + 2, inode.MaxNumber + 257, 1 << 63, math.MaxUint64 - 255,
		math.MaxUint64} {
		if p, err := inode.NewPlacer(end); p != nil || !errors.Is(err, inode.ErrInvalid) {
			t.Errorf("NewPlacer(%d) = %p, %v, want nil, ErrInvalid (ADR 0065 §12)", end, p, err)
		}
	}
}

// TestPlacerAtTheEndOfTheNumbers covers test 25 of ADR 0065 §15, and the choice of
// §7 when no block can begin.
func TestPlacerAtTheEndOfTheNumbers(t *testing.T) {
	runPlacer(t, []placerCase{
		{"one free record", topBlock, func(p placing) {
			p.fails(1, inode.ErrFull)
			p.Learn(5, span(77, 77))
			p.takes(1, number(5, 77))
			p.fails(1, inode.ErrFull)
		}},
		{"the last block can begin", topBlock - 1, func(p placing) {
			p.takes(1, numbers(topBlock-1, 0, 255)...)
			p.fails(1, inode.ErrFull)
			p.fails(2, inode.ErrFull)
		}},
		{"the shared block is used after the first 32 too", topBlock, func(p placing) {
			p.Learn(5, span(0, 39))
			p.takes(1, numbers(5, 0, 39)...)
			p.fails(1, inode.ErrFull)
		}},
	})
}

// TestPlacerSteps covers test 29 of ADR 0065 §15.
func TestPlacerSteps(t *testing.T) {
	d, e := number(1, 0), number(2, 0)
	runPlacer(t, []placerCase{
		// Before the takes at the end, each of the six steps has a block for d. Each step
		// comes when those before it have none.
		{"the order", 100, func(p placing) {
			p.Learn(20, span(0, 9))
			p.Give(number(20, 10), d)
			p.takes(d, number(20, 0))
			p.Learn(30, span(0, 9))
			p.Give(number(30, 10), d)
			p.Learn(40, span(0, 39))
			p.takes(e, number(40, 0))
			p.Learn(51, span(0, 49))
			p.Learn(50, span(0, 49))
			p.Learn(1, span(5, 5))

			// Step 1, which does not count.
			p.takes(d, number(1, 5))
			// Step 2, up to a count of 11.
			p.takes(d, numbers(20, 1, 10)...)
			// Step 3, up to 22.
			p.takes(d, numbers(30, 0, 10)...)
			// Step 4, up to 32.
			p.takes(d, numbers(40, 1, 10)...)
			// Step 5, first with the lower of two equal ones.
			p.takes(d, numbers(50, 0, 49)...)
			p.takes(d, numbers(51, 0, 49)...)
			// Step 6, and again when that block is full.
			p.takes(d, numbers(100, 0, 255)...)
			p.takes(d, number(101, 0))

			// Step 4 for e, up to a count of 30, and then with the next shared block.
			p.takes(e, numbers(40, 11, 39)...)
			p.takes(e, numbers(102, 0, 1)...)
			// Step 6 for e, step 2 for d, and step 4 for a third directory.
			p.takes(e, number(103, 0))
			p.takes(d, number(101, 1))
			p.takes(number(3, 0), number(102, 2))
		}},
		{"the most free records win over the lower block", 100, func(p placing) {
			p.Learn(5, span(0, 39))
			p.Learn(6, span(0, 40))
			p.Learn(7, span(0, 38))
			p.takes(1, number(6, 0))
		}},
		{"31 free records are too few for a shared block", 100, func(p placing) {
			p.Learn(5, span(0, 30))
			p.takes(1, number(100, 0))
		}},
		{"32 free records are enough for a shared block", 100, func(p placing) {
			p.Learn(5, span(0, 31))
			p.takes(1, number(5, 0))
		}},
		{"31 free records are too few for a current block", 100, func(p placing) {
			p.takes(1, numbers(100, 0, 31)...)
			p.Learn(5, span(0, 30))
			p.takes(1, number(101, 0))
		}},
		{"32 free records are enough for a current block", 100, func(p placing) {
			p.takes(1, numbers(100, 0, 31)...)
			p.Learn(5, span(0, 31))
			p.takes(1, number(5, 0))
		}},
		{"numbers 0 and 1 are no free records", 100, func(p placing) {
			p.Learn(0, span(0, 32))
			p.takes(d, number(100, 0))
		}},
		{"32 free records beside the numbers 0 and 1", 100, func(p placing) {
			p.Learn(0, span(0, 33))
			p.takes(d, number(0, 2))
		}},
	})
}

// TestPlacerGive covers test 23 of ADR 0065 §15, and what §7 and §12 say of step 3.
func TestPlacerGive(t *testing.T) {
	cases := []placerCase{
		{"a directory that is not followed", 60, func(p placing) {
			p.Learn(5, span(0, 9))
			p.Give(number(5, 10), 1)
			p.takes(1, numbers(5, 0, 10)...)
			p.takes(1, number(60, 0))
		}},
		{"after the first 32", 60, func(p placing) {
			p.takes(1, numbers(60, 0, 31)...)
			p.takes(1, numbers(61, 0, 255)...)
			p.Learn(5, span(0, 9))
			p.Give(number(5, 10), 1)
			p.takes(1, number(5, 0))
		}},
		{"8 free records are enough", 60, func(p placing) {
			p.Learn(5, span(0, 6))
			p.Give(number(5, 10), 1)
			p.takes(1, number(5, 0))
		}},
		{"7 free records are too few", 60, func(p placing) {
			p.Learn(5, span(0, 5))
			p.Give(number(5, 10), 1)
			p.takes(1, number(60, 0))
		}},
		{"a number that is free already", topBlock, func(p placing) {
			p.Learn(5, inode.Mask{})
			p.Give(number(5, 9), 1)
			p.Give(number(5, 9), 1)
			p.takes(1, number(5, 9))
			p.fails(1, inode.ErrFull)
		}},
		{"only the directory of the give", 60, func(p placing) {
			p.Learn(5, span(0, 9))
			p.Give(number(5, 10), 2)
			p.takes(1, number(60, 0))
			p.takes(2, number(5, 0))
		}},
		{"step 3 takes the shared block", 60, func(p placing) {
			p.takes(2, number(60, 0))
			p.Give(number(60, 0), 1)
			p.takes(1, number(60, 0))
			p.takes(2, number(61, 0)) // there was no shared block
			p.Give(number(60, 0), 3)
			p.takes(3, number(61, 1)) // block 60 is the current block of 1
		}},
		{"the list has the 8 newest", 60, func(p placing) {
			for b := uint64(10); b < 19; b++ {
				p.Learn(b, span(0, 7))
				p.Give(number(b, 10), 1)
			}
			for b := uint64(18); b > 10; b-- {
				p.takes(1, append(numbers(b, 0, 7), number(b, 10))...)
			}
			p.takes(1, number(60, 0))
		}},
		{"a give ends what is known of a directory", 60, func(p placing) {
			p.takes(1, number(60, 0))
			p.Learn(20, span(0, 9))
			p.Give(number(20, 10), number(60, 0))
			p.Give(number(60, 0), 1)
			p.takes(1, number(60, 0))
			p.Forget(60)
			p.takes(number(60, 0), number(61, 0))
		}},
		{"so does a give in a block that is not known", 60, func(p placing) {
			p.takes(1, number(60, 0))
			p.Learn(20, span(0, 9))
			p.Give(number(20, 10), number(60, 0))
			p.Forget(60)
			p.Give(number(60, 0), 1)
			p.knows(false, 60)
			p.takes(number(60, 0), number(61, 0))
		}},
	}
	for _, free := range []int{8, 31} {
		cases = append(cases, placerCase{fmt.Sprintf("in a block that is not known, and then has %d free records", free), 60, func(p placing) {
			p.takes(1, numbers(60, 0, 31)...)
			p.Give(number(5, 0), 1)
			p.Learn(5, span(0, free-1))
			p.takes(1, number(61, 0))
		}})
	}
	runPlacer(t, cases)
}

// TestPlacerForget covers test 30 of ADR 0065 §15, and the fixed case of test 22.
func TestPlacerForget(t *testing.T) {
	runPlacer(t, []placerCase{
		{"shared", 6, func(p placing) {
			p.Learn(5, span(0, 39))
			p.takes(1, numbers(5, 0, 29)...)
			p.Forget(5)
			p.Learn(5, span(30, 39))
			p.takes(1, 1536)
		}},
		{"current", 6, func(p placing) {
			p.Learn(5, span(0, 9))
			p.Give(1290, 1)
			p.takes(1, 1280)
			p.Forget(5)
			p.Learn(5, span(1, 5))
			p.takes(1, 1536)
		}},
		{"step 3", 6, func(p placing) {
			p.Learn(5, span(0, 9))
			p.Give(1290, 1)
			p.Forget(5)
			p.Learn(5, span(0, 10))
			p.takes(1, 1536)
		}},
		{"shared, and not learned again", 6, func(p placing) {
			p.Learn(5, span(0, 49))
			p.takes(1, 1280)
			p.Forget(5)
			p.knows(false, 5)
			p.takes(1, numbers(6, 0, 30)...)
			p.takes(1, number(7, 0)) // Forget kept the count
		}},
		{"current, and not learned again", 6, func(p placing) {
			p.Learn(5, span(0, 9))
			p.Give(1290, 1)
			p.takes(1, 1280)
			p.Forget(5)
			p.takes(1, 1536)
		}},
		{"the own block", 6, func(p placing) {
			p.Learn(0, span(2, 9))
			p.takes(1, 2)
			p.Forget(0)
			p.takes(1, 1536)
		}},
		// The fixed case of test 22: the caller still holds 1280, so its mask has a 0 there.
		{"32 free records after a new learn", 6, func(p placing) {
			p.Learn(5, span(0, 32))
			p.takes(1, 1280)
			p.Forget(5)
			p.Learn(5, span(1, 32))
			p.knows(true, 5)
			p.takes(1, 1281)
		}},
		{"the end does not change", 6, func(p placing) {
			p.takes(1, 1536)
			p.Forget(6)
			p.takes(1, number(7, 0))
			p.Learn(6, span(1, 255))
			p.knows(true, 6)
		}},
	})
}

// TestPlacerUndo covers test 31 of ADR 0065 §15, and what §7 says of an Undo.
func TestPlacerUndo(t *testing.T) {
	runPlacer(t, []placerCase{
		{"the number and the count", 6, func(p placing) {
			p.takes(1, numbers(6, 0, 19)...)
			p.Undo(number(6, 5), 1)
			p.takes(1, number(6, 5))
			p.takes(1, numbers(6, 20, 31)...)
			p.takes(1, number(7, 0))
		}},
		{"in the own block the count stays", 6, func(p placing) {
			p.takes(1, numbers(6, 0, 31)...)
			p.Learn(0, span(9, 9))
			p.takes(1, 9)
			p.Undo(9, 1)
			p.takes(1, 9)
			p.takes(1, number(7, 0))
		}},
		{"in a block that is not known only the count changes", 6, func(p placing) {
			p.takes(1, numbers(6, 0, 31)...)
			p.Forget(6)
			p.Undo(number(6, 3), 1)
			p.knows(false, 6)
			p.takes(1, number(7, 0)) // by step 4, as the next line shows
			p.takes(2, number(7, 1))
			p.takes(1, number(8, 0))
		}},
		{"a block that a take began", 6, func(p placing) {
			p.takes(1, number(6, 0))
			p.Undo(number(6, 0), 1)
			p.knows(true, 6)
			// Block 6 is still the shared one. Else step 4 would choose block 5.
			p.Learn(5, span(0, 255))
			p.takes(1, number(6, 0))
			p.Forget(5)
			p.takes(1, numbers(6, 1, 31)...)

			p.takes(1, number(7, 0))
			p.Undo(number(7, 0), 1)
			p.Undo(number(6, 5), 1)
			p.knows(true, 7)
			// The count is 31, and block 7 is still current. Else step 4 would give 5 of block 6.
			p.takes(1, number(7, 0))
			p.takes(2, number(6, 5))
			p.takes(2, numbers(6, 32, 62)...)
			// The end did not go back.
			p.takes(2, number(8, 0))
		}},
		{"a number that is free already", topBlock, func(p placing) {
			p.Learn(5, span(9, 9))
			p.takes(1, number(5, 9))
			p.Undo(number(5, 9), 1)
			p.Undo(number(5, 9), 1)
			p.takes(1, number(5, 9))
			p.fails(1, inode.ErrFull)
		}},
		{"a directory whose creation is undone", 60, func(p placing) {
			p.takes(1, number(60, 0))
			p.Learn(20, span(0, 9))
			p.Give(number(20, 10), number(60, 0))
			p.Undo(number(60, 0), 1)
			p.takes(1, number(60, 0))
			p.Forget(60)
			p.takes(number(60, 0), number(20, 0))
		}},
	})
}

// TestPlacerLearn covers test 32 of ADR 0065 §15, and the masks of §12.
func TestPlacerLearn(t *testing.T) {
	runPlacer(t, []placerCase{
		{"a known block with more free records", topBlock, func(p placing) {
			p.Learn(5, span(3, 4))
			p.Learn(5, span(0, 255))
			p.takes(1, numbers(5, 3, 4)...)
			p.Learn(5, span(0, 255))
			p.fails(1, inode.ErrFull)
		}},
		{"a known block with fewer free records", topBlock, func(p placing) {
			p.Learn(5, span(3, 4))
			p.Learn(5, inode.Mask{})
			p.takes(1, numbers(5, 3, 4)...)
		}},
		{"the ends of the words", topBlock, func(p placing) {
			p.Learn(5, inode.Mask{1<<63 | 1, 1<<63 | 1, 1<<63 | 1, 1<<63 | 1})
			for _, i := range []int{0, 63, 64, 127, 128, 191, 192, 255} {
				p.takes(1, number(5, i))
			}
			p.fails(1, inode.ErrFull)
		}},
		{"block 0", topBlock, func(p placing) {
			p.Learn(0, span(0, 255))
			p.takes(1, numbers(0, 2, 255)...)
			p.fails(1, inode.ErrFull)
		}},
		{"block 0 with only the numbers 0 and 1", topBlock, func(p placing) {
			p.Learn(0, span(0, 1))
			p.knows(true, 0)
			p.fails(1, inode.ErrFull)
		}},
	})
}

// TestPlacerFullBlocksKeepTheirRoles covers that detail of ADR 0065 §7.
func TestPlacerFullBlocksKeepTheirRoles(t *testing.T) {
	runPlacer(t, []placerCase{
		{"current", 60, func(p placing) {
			p.Learn(20, span(0, 9))
			p.Give(number(20, 10), 1)
			p.takes(1, numbers(20, 0, 10)...)
			p.Give(number(20, 4), 2)
			p.takes(1, number(20, 4))
			p.takes(1, number(60, 0))
		}},
		{"shared", 60, func(p placing) {
			p.Learn(5, span(0, 31))
			p.takes(1, numbers(5, 0, 31)...)
			p.Give(number(5, 3), 2)
			p.takes(3, number(5, 3))
			p.takes(3, number(60, 0))
		}},
	})
}

// TestPlacerNoGrowth covers test 34 of ADR 0065 §15.
func TestPlacerNoGrowth(t *testing.T) {
	runPlacer(t, []placerCase{
		{"the current and the shared block were past the end", 10, func(p placing) {
			p.takes(1, numbers(10, 0, 31)...)
			p.takes(1, number(11, 0))
			p.NoGrowth(2560)
			p.knows(false, 10, 11)
			p.fails(1, inode.ErrNoGrowth)
			p.fails(2, inode.ErrNoGrowth)
			p.Learn(10, span(0, 255))
			p.Learn(11, span(0, 255))
			p.knows(false, 10, 11)
			p.fails(1, inode.ErrNoGrowth)
			p.Learn(9, span(3, 4))
			p.takes(1, numbers(9, 3, 4)...)
			p.fails(1, inode.ErrNoGrowth)
			p.Give(number(9, 200), 1)
			p.takes(1, number(9, 200))
			p.fails(1, inode.ErrNoGrowth)
		}},
		{"5, 9 and 9 free records", 10, func(p placing) {
			p.NoGrowth(2560)
			p.Learn(3, span(0, 4))
			p.Learn(7, span(0, 8))
			p.Learn(4, span(10, 18))
			// The block gets no role, so each take looks for the most free records again.
			p.takes(1, number(4, 10), number(7, 0), number(4, 11), number(7, 1))
			rest := slices.Concat(numbers(3, 0, 4), numbers(4, 12, 18), numbers(7, 2, 8))
			var got []inode.Number
			for range rest {
				n, err := p.Take(1)
				if err != nil {
					p.t.Fatalf("Take = %v after %d of %d free records, want all of them (ADR 0065 §15)", err, len(got), len(rest))
				}
				got = append(got, n)
			}
			slices.Sort(got)
			if !slices.Equal(got, rest) {
				p.t.Errorf("the last Takes give %v, want each of %v once (ADR 0065 §15)", got, rest)
			}
			p.fails(1, inode.ErrNoGrowth)
		}},
		{"a block that another directory uses", 6, func(p placing) {
			p.Learn(4, span(0, 9))
			p.Give(number(4, 10), 2)
			p.takes(2, number(4, 0))
			p.NoGrowth(1536)
			p.takes(1, number(4, 1))
			p.takes(2, number(4, 2))
			p.Learn(3, span(0, 10))
			p.takes(2, number(4, 3)) // it kept its role
			p.takes(1, number(3, 0)) // block 4 gave 1 no role
		}},
		{"steps 1 to 5 stay", 6, func(p placing) {
			p.NoGrowth(1536)
			p.Learn(3, span(0, 63))
			p.Learn(4, span(0, 39))
			p.takes(1, numbers(3, 0, 31)...)
			p.takes(1, number(4, 0))
			p.takes(2, number(3, 32))
			p.takes(1, number(4, 1))
		}},
		{"a lower end, and then a higher one", 6, func(p placing) {
			p.Learn(3, span(0, 0))
			p.Learn(4, span(0, 0))
			p.NoGrowth(1024)
			p.knows(true, 3)
			p.knows(false, 4)
			p.NoGrowth(1536)
			p.Learn(4, span(0, 0))
			p.knows(false, 4)
			p.takes(1, number(3, 0))
			p.fails(1, inode.ErrNoGrowth)
		}},
		{"at the end of the numbers", topBlock, func(p placing) {
			p.fails(1, inode.ErrFull)
			p.NoGrowth(inode.MaxNumber + 1)
			p.fails(1, inode.ErrNoGrowth)
		}},
	})
}

// TestPlacerLimitsOfMemory covers the 8,192 blocks and 4,096 directories of ADR
// 0065 §7.
func TestPlacerLimitsOfMemory(t *testing.T) {
	runPlacer(t, []placerCase{
		{"blocks", 100_000, func(p placing) {
			for b := uint64(1); b <= 8192; b++ {
				p.Learn(b, inode.Mask{})
			}
			p.knows(true, 1, 2, 8192)
			p.Learn(8193, inode.Mask{})
			p.knows(false, 1)
			p.knows(true, 2, 8192, 8193)
		}},
	})
	for _, tc := range []struct {
		others int
		want   inode.Number
	}{
		{4095, number(20, 1)},
		{4096, number(100, 0)}, // directory 1 is forgotten, so this is step 4
	} {
		t.Run(fmt.Sprintf("a directory and %d others", tc.others), func(t *testing.T) {
			p := newPlacing(t, 100_000)
			p.Learn(20, span(0, 9))
			p.Give(number(20, 10), 1)
			p.takes(1, number(20, 0))
			for i := range tc.others {
				n := number(100, i)
				p.Learn(uint64(n)/256, inode.Mask{})
				p.Give(n, number(50_000, i))
			}
			p.takes(1, tc.want)
		})
	}
}

// TestPlacerIgnoresWhatIsOutOfRange covers the invalid arguments of ADR 0065 §12.
// Each call alone must leave the numbers that follow as they are without it.
func TestPlacerIgnoresWhatIsOutOfRange(t *testing.T) {
	d, used := number(1, 0), number(5, 200)
	all := span(0, 255)
	after := func(t *testing.T, call func(p placing)) []inode.Number {
		t.Helper()
		p := newPlacing(t, 6)
		p.Learn(0, span(2, 9))
		p.Learn(5, span(0, 49))
		p.takes(1, 2)
		p.takes(d, number(5, 0))
		p.Give(number(5, 60), d)
		call(p)
		p.knows(true, 0, 5)
		p.knows(false, 1, 2, 3, 4, 6, 7, topBlock, 1<<56, 1<<56+5, math.MaxUint64)
		var got []inode.Number
		for i := range 300 {
			n, err := p.Take([]inode.Number{1, d, number(2, 0)}[i%3])
			if err != nil {
				t.Fatalf("Take = %v, want a number (ADR 0065 §12)", err)
			}
			got = append(got, n)
		}
		return got
	}
	want := after(t, func(placing) {})

	calls := make(map[string]func(p placing))
	for _, bad := range []inode.Number{0, inode.MaxNumber + 1, 1<<56 + 1, math.MaxUint64} {
		calls[fmt.Sprintf("Take(%d)", bad)] = func(p placing) { p.fails(bad, inode.ErrInvalid) }
		calls[fmt.Sprintf("Give(%d, %d)", used, bad)] = func(p placing) { p.Give(used, bad) }
		calls[fmt.Sprintf("Undo(%d, %d)", used, bad)] = func(p placing) { p.Undo(used, bad) }
	}
	for _, bad := range []inode.Number{0, 1, inode.MaxNumber + 1, 1<<56 + 3, math.MaxUint64} {
		calls[fmt.Sprintf("Give(%d, %d)", bad, d)] = func(p placing) { p.Give(bad, d) }
		calls[fmt.Sprintf("Undo(%d, %d)", bad, d)] = func(p placing) { p.Undo(bad, d) }
	}
	for _, bad := range []uint64{6, 7, topBlock, 1 << 56, 1<<56 + 5, math.MaxUint64} {
		calls[fmt.Sprintf("Learn(%d)", bad)] = func(p placing) { p.Learn(bad, all) }
		calls[fmt.Sprintf("Forget(%d)", bad)] = func(p placing) { p.Forget(bad) }
	}
	for _, bad := range []inode.Number{0, 1, 255, 257, 1535, 1537, 1792, inode.MaxNumber, inode.MaxNumber + 1, math.MaxUint64 - 255, math.MaxUint64} {
		calls[fmt.Sprintf("NoGrowth(%d)", bad)] = func(p placing) { p.NoGrowth(bad) }
	}
	for what, call := range calls {
		t.Run(what, func(t *testing.T) {
			if got := after(t, call); !slices.Equal(got, want) {
				t.Errorf("the numbers after %s are %v, want %v, as without it (ADR 0065 §12)", what, got, want)
			}
		})
	}
}

// population is a caller of the Placer that makes and removes objects.
type population struct {
	t       *testing.T
	p       placing
	used    map[inode.Number]bool
	inBlock map[uint64]int
}

// newPopulation has only the root directory.
func newPopulation(t *testing.T) *population {
	p := newPlacing(t, 1)
	p.Learn(0, span(2, 255))
	return &population{t: t, p: p, used: map[inode.Number]bool{1: true}, inBlock: map[uint64]int{0: 1}}
}

func (w *population) add(dir inode.Number) inode.Number {
	w.t.Helper()
	// The caller learns the block of the directory first. It is known here.
	w.p.Learn(uint64(dir)/256, inode.Mask{})
	n, err := w.p.Take(dir)
	if err != nil || n < 2 || w.used[n] {
		w.t.Fatalf("Take(%d) = %d, %v, want a number that is not used (ADR 0065 §7)", dir, n, err)
	}
	w.used[n] = true
	w.inBlock[uint64(n)/256]++
	return n
}

func (w *population) remove(n inode.Number) {
	b := uint64(n) / 256
	delete(w.used, n)
	w.inBlock[b]--
	if w.inBlock[b] == 0 {
		delete(w.inBlock, b)
	}
}

// wantDense checks the number of blocks in use, in percent of the least one. That
// is the number for the used records and record 0.
func (w *population) wantDense(what string, percent int) {
	w.t.Helper()
	least := (len(w.used) + 1 + 255) / 256
	got := len(w.inBlock)
	w.t.Logf("%s: %d blocks for %d used records, where the least number is %d", what, got, len(w.used), least)
	if got*100 > least*percent {
		w.t.Errorf("%s: %d used records are in %d blocks, want at most %d%% of %d (ADR 0065 §15)", what, len(w.used), got, percent, least)
	}
}

// TestPlacerManySmallDirectories covers test 21 of ADR 0065 §15.
func TestPlacerManySmallDirectories(t *testing.T) {
	w := newPopulation(t)
	var dirs []inode.Number
	for range 1000 {
		dirs = append(dirs, w.add(1))
	}
	for _, d := range dirs {
		for range 10 {
			w.add(d)
		}
	}
	w.wantDense("1,000 directories of 10 files", 110)
}

// TestPlacerStaysDense covers test 33 of ADR 0065 §15. The directories are filled in
// turn, one file at a time.
func TestPlacerStaysDense(t *testing.T) {
	type file struct{ n, dir inode.Number }
	w := newPopulation(t)
	rng := rand.New(rand.NewPCG(65, 33))
	var dirs []inode.Number
	for range 200 {
		dirs = append(dirs, w.add(1))
	}
	var files []file
	for range 1000 {
		for _, d := range dirs {
			files = append(files, file{w.add(d), d})
		}
	}
	w.wantDense("at the start", 125)

	var removed []file
	fresh := make(map[inode.Number]bool) // made since the last point
	for op := 1; op <= 200_000; op++ {
		i := rng.IntN(len(files))
		w.remove(files[i].n)
		// No point has sealed a fresh one, so no Give is due (ADR 0065 §16).
		if !fresh[files[i].n] {
			removed = append(removed, files[i])
		}
		d := dirs[rng.IntN(len(dirs))]
		files[i] = file{w.add(d), d}
		fresh[files[i].n] = true
		if op%50 == 0 {
			for _, f := range removed {
				w.p.Give(f.n, f.dir)
			}
			removed = removed[:0]
			clear(fresh)
		}
		if op%50_000 == 0 {
			w.wantDense(fmt.Sprintf("after %d removals", op), 125)
		}
	}
}
