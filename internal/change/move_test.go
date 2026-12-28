package change_test

// Tests of moves, part P5b of ADR 0068, stage 4: IsBelow and its walk upward, the number of moves, the
// floor of the charge while a walk is open, and the largest calls. §3, §8 and §13 there have the
// contract, §14 the tests, and ADR 0065 §9 the walk.
//
// Each step that is applied here keeps the duty of a caller: after it, each directory but the root has a
// name in the directory that its Parent names. The exceptions are TestLargestCallsWithFullNodes and
// TestChargeOfALackedNode. The stored trees there do not have the names of all their directories. That does
// not matter: the package does not check the duty, these tests remove and replace no directory that a walk
// passes, and what they check is the charge and the blocks, which such a name in another directory cannot
// change.

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"math/rand/v2"
	"runtime"
	"slices"
	"testing"
	"weak"

	"strata/internal/block"
	"strata/internal/budget"
	"strata/internal/change"
	"strata/internal/dir"
	"strata/internal/inode"
	"strata/internal/seal"
	"strata/internal/tree"
	"strata/internal/vfs"
)

const (
	// walkFloor is what a walk that has not ended has for new blocks: 195 KiB (ADR 0068 §8).
	walkFloor = 195 * kib

	// moveSeed is the seed of the random moves.
	moveSeed = 68_054
)

// The directories of the small tests: dirA with dirB in it, and dirC in that. dirE is beside dirA. All
// their records are in block 0 of the inode file, as is that of fileB.
const (
	dirC inode.Number = 13
	dirE inode.Number = 14
)

// fewDirs is a filesystem with these directories and fileB.
func fewDirs(t *testing.T) *filesystem {
	t.Helper()
	f := newFilesystem(t, slot, map[inode.Number]*builtFile{fileB: build(t, fullModel(slot, 200))})
	f.plant(map[inode.Number]inode.Number{dirA: inode.Root, dirB: dirA, dirC: dirB, dirE: inode.Root}, nil)
	return f
}

// parentOf is a SetRecord that gives a directory another parent and changes nothing else.
func (f *filesystem) parentOf(n, to inode.Number) op {
	f.t.Helper()
	r := f.record(n)
	r.Parent = to
	return setRecord(n, r)
}

// answers checks what IsBelow says. The harness compares it with the parents that the test knows too.
func (f *filesystem) answers(d, top inode.Number, want bool) {
	f.t.Helper()
	c := f.call(isBelow(d, top))
	_, err := c.run()
	got := errors.Is(err, errBelow)
	if err != nil && !got {
		f.fatal("IsBelow of %d and %d = %v, want an answer (ADR 0068 §13)", d, top, err)
	}
	if got != want {
		f.fatal("IsBelow of %d and %d = %v, want %v (ADR 0068 §13)", d, top, got, want)
	}
	f.must(c.wrong)
}

// afterAsking is a step that asks IsBelow, whatever that says, and then does these ops.
func afterAsking(d, top inode.Number, then ...op) func(*change.Step) error {
	return func(s *change.Step) error {
		if _, err := s.IsBelow(d, top); err != nil {
			return err
		}
		return stepOf(then...)(s)
	}
}

// applied does the ops of a call of f.call in the models, after an Apply of the test that succeeded.
func (f *filesystem) applied(c *call) {
	f.t.Helper()
	f.must(c.wrong)
	f.touched = f.touched[:0]
	for _, o := range c.ops {
		o = o.with(c.made)
		f.touched = append(f.touched, o.n)
		f.change(o)
	}
	c.release()
	f.counter++
	f.dirty = true
	if rise := c.after - c.before; rise > c.need.Charge() {
		f.fatal("Apply raises the live charge by %d, and Charge is %d (ADR 0068 §8)", rise, c.need.Charge())
	}
	f.verify(false)
}

// goesAgain checks that an Apply gives ErrAgain and changes nothing.
func (f *filesystem) goesAgain(what string, c *call) {
	f.t.Helper()
	f.still(what, func() {
		if _, err := c.apply(); !errors.Is(err, change.ErrAgain) {
			f.fatal("%s: Apply = %v, want ErrAgain, since the walk must begin anew (ADR 0068 §3, §13)", what, err)
		}
	})
}

// endsBelow takes a move to its end, which must be the answer true, and changes nothing.
func (f *filesystem) endsBelow(what string, c *call) {
	f.t.Helper()
	f.still(what, func() {
		if _, err := c.run(); !errors.Is(err, errBelow) {
			f.fatal("%s: the move ends with %v, want the answer true of IsBelow (ADR 0068 §3)", what, err)
		}
	})
	f.must(c.wrong)
}

// waitsFor looks until a look names this block. It does not fetch that.
func (f *filesystem) waitsFor(c *call, r block.Ref) {
	f.t.Helper()
	for {
		err := c.look()
		if !errors.Is(err, change.ErrAgain) {
			f.fatal("Look = %v before a look that names %v, want ErrAgain, or the case shows nothing (ADR 0068 §3)", err, r)
		}
		if slices.Contains(c.need.Refs(), r) {
			return
		}
		f.must(c.fetch())
	}
}

// TestIsBelow covers ADR 0068 §13: the answers, also after a move that the live set, the sealed set or
// the stored root has, and the arguments that are refused.
func TestIsBelow(t *testing.T) {
	for _, b := range []boundary{nothing, sealOnly, storedPoint, failedPoint} {
		t.Run(b.String(), func(t *testing.T) {
			f := fewDirs(t)
			f.answers(dirB, dirB, true)
			f.answers(dirC, dirB, true)
			f.answers(dirC, dirA, true)
			f.answers(dirE, dirA, false)
			f.answers(dirA, dirC, false)
			f.answers(inode.Root, dirA, false)
			f.answers(dirC, inode.Root, true)
			f.answers(inode.Root, inode.Root, true)

			f.do(f.move(dirB, dirE)...)
			f.cross(b)
			f.answers(dirC, dirE, true)
			f.answers(dirC, dirB, true)
			f.answers(dirC, dirA, false)
			f.do(f.move(dirE, dirA)...)
			f.answers(dirC, dirA, true)

			// After a seal alone, the sealed set has dirE as the parent of dirB, and the live one the root.
			f.do(f.move(dirB, inode.Root)...)
			f.answers(dirC, dirA, false)
			f.answers(dirC, dirE, false)
			f.do(f.move(dirB, dirE)...)
			f.answers(dirC, dirA, true)
			f.endsBelow("a move into the own subtree", f.call(f.move(dirA, dirC)...))
			f.settle()
			f.answers(dirC, dirA, true)
		})
	}
	t.Run("refused", func(t *testing.T) {
		f := fewDirs(t)
		f.refused("a second pair, with another top", afterAsking(dirC, dirA, isBelow(dirC, dirE)), change.ErrInvalid)
		f.refused("a second pair, with another d", afterAsking(dirC, dirE, isBelow(dirB, dirE)), change.ErrInvalid)
		f.refused("a second pair, turned round", afterAsking(dirE, dirC, isBelow(dirC, dirE)), change.ErrInvalid)
		for _, n := range []inode.Number{0, fileB, 200, inode.MaxNumber, inode.MaxNumber + 1} {
			f.refused(fmt.Sprintf("d is %d, which is no directory in use", n), stepOf(isBelow(n, dirA)), change.ErrInvalid)
			f.refused(fmt.Sprintf("top is %d, which is no directory in use", n), stepOf(isBelow(dirA, n)), change.ErrInvalid)
		}
		f.do(isBelow(dirE, dirA), isBelow(dirE, dirA))
		f.settle()
	})
}

// The directories of the tests of two moves, each in a block of its own. moveD is below upper1, and that
// is below upper2.
var (
	moveD  = at(1, 1)
	upper1 = at(2, 1)
	upper2 = at(3, 1)
	moveX  = at(4, 1)
	moveW  = at(5, 1)
)

// TestTwoMoves covers ADR 0068 §3: a move that another one overtook walks again. It does so when its walk
// has ended, and when it waits for a block of the walk and is past the directory that the other one moves.
func TestTwoMoves(t *testing.T) {
	for _, waits := range []bool{false, true} {
		for _, to := range []inode.Number{moveX, moveW} {
			for _, b := range []boundary{nothing, sealOnly, storedPoint, failedPoint} {
				t.Run(fmt.Sprintf("it waits: %v, the other move goes to %d, then %v", waits, to, b), func(t *testing.T) {
					f := newFilesystem(t, slot, nil)
					f.plant(map[inode.Number]inode.Number{moveD: upper1, upper1: upper2, upper2: inode.Root, moveX: inode.Root, moveW: inode.Root}, nil)
					c := f.call(f.move(moveX, moveD)...)
					c.room = muchRoom
					if waits {
						f.waitsFor(c, f.inodeRef(blockOf(upper2)))
					} else {
						f.must(c.prepare())
					}
					f.do(f.move(upper1, to)...)
					f.cross(b)
					if waits {
						f.must(c.fetch())
					} else {
						f.goesAgain("the first move, after the second one", c)
						f.must(c.fetch())
					}
					if to == moveX {
						f.endsBelow("the first move, whose target is now below what it moves", c)
					} else {
						f.finish(c)
						f.answers(moveX, upper1, true)
					}
					f.settle()
				})
			}
		}
	}
}

// climb is an inode file with a chain of directories. Each ancestor of d is under a node of level 0 of
// its own, and so are d, top and later. top and the last ancestor are in the root directory.
type climb struct {
	f      *filesystem
	s      *sparse
	chain  []inode.Number // the ancestors of d without the root directory, from the lowest one on
	d, top inode.Number
	later  inode.Number // a file
	nodes  int64        // the children of the top node of the inode file
}

func newClimb(t *testing.T, ancestors int) *climb {
	t.Helper()
	f := newFilesystem(t, slot, nil)
	place := func(i int) inode.Number { return at(uint64(i+1)*nodeSlots+5, 3) }
	w := &climb{f: f, d: place(ancestors), top: place(ancestors + 1), later: place(ancestors + 2), nodes: int64(ancestors) + 4}
	parents := map[inode.Number]inode.Number{w.d: place(0), w.top: inode.Root}
	for i := range ancestors {
		w.chain = append(w.chain, place(i))
		parents[place(i)] = place(i + 1)
	}
	parents[place(ancestors-1)] = inode.Root
	records := f.family(parents)
	records[w.later] = fileRecord(w.later, tree.Root{})
	w.s = f.sparseInodes(records)
	f.useInodes(w.s.flat(uint64(w.nodes)))
	return w
}

// node and leaf are the two blocks on the way to the record of n, below the top node.
func (w *climb) node(n inode.Number) block.Ref {
	return w.s.lows[blockOf(n)/nodeSlots]
}

func (w *climb) leaf(n inode.Number) block.Ref {
	return block.Ref{Kind: seal.KindInodeFile, Name: w.s.real[blockOf(n)]}
}

// TestWalkOf100Ancestors covers ADR 0068 §3, §8 and §13: what a long walk asks for, what it keeps, and
// what it is charged, also after an ErrRoom in the middle of it, and after a Drop when it has ended.
func TestWalkOf100Ancestors(t *testing.T) {
	const ancestors, dropAt = 100, 50
	for _, drops := range []bool{false, true} {
		t.Run(fmt.Sprintf("with two Drops: %v", drops), func(t *testing.T) {
			w := newClimb(t, ancestors)
			f := w.f
			top := block.Ref{Kind: seal.KindIndirect, Name: f.root.Tree.Name}

			// first has the blocks that the step needs before it comes to IsBelow. old has the charge of each
			// block of the change, and walk the place of the ancestor for each block of the walk.
			first := []block.Ref{top, w.node(inode.Root), w.leaf(inode.Root)}
			last := []block.Ref{w.node(w.later), w.leaf(w.later)}
			old := map[block.Ref]int64{top: upperCharge(w.nodes)}
			for _, n := range []inode.Number{inode.Root, w.d, w.top, w.later} {
				old[w.node(n)], old[w.leaf(n)] = nodeCharge(int64(nodeSlots)), inodeCharge
			}
			walk := make(map[block.Ref]int)
			for i, n := range w.chain {
				walk[w.node(n)], walk[w.leaf(n)] = i, i
			}

			// The last op needs further blocks after the end of the walk.
			c := f.call(append(f.move(w.top, w.d), setRecord(w.later, withMode(f.record(w.later), 0o640)))...)
			c.room, c.limit = muchRoom, 1000
			asks := make(map[block.Ref]int)
			given := make(map[block.Ref]weak.Pointer[byte])
			since := make(map[block.Ref]bool) // the blocks of the change that were asked for since the last Drop
			reached, seenLive, floors := 0, 0, 0
			isNoted, hasEnded, isDropped, isBack, endDropped := false, false, false, true, false
			name := int64(len(f.nameOf(w.top)))

			// The looks after the second Drop: those that lack a block before IsBelow, those in which IsBelow lacks
			// one on the way to d or top, and those after its answer.
			endBefore, endAsking, endAnswered := 0, 0, 0
			for {
				err := c.look()
				if err != nil && !errors.Is(err, change.ErrAgain) {
					f.fatal("Look = %v, want nil or ErrAgain (ADR 0068 §3)", err)
				}
				refs := slices.Clone(c.need.Refs())

				// What the Need still has: blocks of the change, and the way to one ancestor. A block that it asks
				// for now is on that way too. After the end of the walk it has none.
				runtime.GC()
				ways := make(map[int]int)
				for _, r := range refs {
					hasEnded = hasEnded || slices.Contains(last, r)
					if i, ok := walk[r]; ok {
						ways[i]++
					}
				}
				for r, p := range given {
					if p.Value() == nil {
						continue
					}
					if i, ok := walk[r]; ok {
						ways[i]++
					} else {
						seenLive++
					}
				}
				if len(ways) > 1 {
					f.fatal("after look %d the Need has or asks for blocks on the ways to %d ancestors, want at most one (ADR 0068 §3)", c.rounds, len(ways))
				}
				if (hasEnded || err == nil) && len(ways) > 0 {
					f.fatal("after look %d the walk has ended, and the Need still has or asks for a block that only the walk needs (ADR 0068 §3)", c.rounds)
				}
				if err == nil {
					// All blocks, old and new, four objects of which two have changed names, a name that goes, and one that
					// comes. There is no floor.
					want := 4*objectCharge + 4*kib + 3*name + 18
					for _, one := range old {
						want += 2 * one
					}
					if got := c.need.Charge(); got != want {
						f.fatal("Charge = %d after the look that lacks nothing, want %d, without the floor (ADR 0068 §8, §13)", got, want)
					}
					break
				}

				isBefore, isAnswered, isChange, asksWalk := false, false, false, false
				for _, r := range refs {
					asks[r]++
					isBefore = isBefore || slices.Contains(first, r)
					isAnswered = isAnswered || slices.Contains(last, r)
					i, ok := walk[r]
					if _, isOld := old[r]; isOld == ok {
						f.fatal("a look names %v, which neither the step nor the walk needs (ADR 0068 §3)", r)
					}
					if !ok {
						isChange = true
						since[r] = true
						continue
					}
					asksWalk = true
					if i < reached || i > reached+1 {
						f.fatal("a look asks for a block of ancestor %d, and the walk was at %d, want the same or the next one (ADR 0068 §3)", i, reached)
					}
					reached = i
				}
				isNoted = isNoted || !isBefore

				// The first look after a Drop that has the blocks of the change goes on where the walk was.
				if isDropped && !isBack && !isChange {
					isBack = true
					if reached != dropAt || !asksWalk {
						f.fatal("the first look after Drop that has the blocks of the change names %v, want a block on the way to ancestor %d (ADR 0068 §3)",
							refs, dropAt)
					}
				}

				// The floor counts if IsBelow gave no answer, also when the walk has ended: without the record of d it
				// does not know whether d is still the same directory. In a run that stops before IsBelow, it counts
				// only if the Need has noted a walk that has not ended.
				hasFloor := !isAnswered
				if isBefore {
					hasFloor = isNoted && !hasEnded
				}
				if endDropped {
					switch {
					case isBefore:
						endBefore++
					case isAnswered:
						endAnswered++
					default:
						endAsking++
					}
				}

				// The charge has the old blocks of the change that this run asked for, and the floor.
				want := int64(0)
				for r := range since {
					if r == top && slices.Contains(refs, r) {
						want += 64*kib + kib
					} else {
						want += old[r]
					}
				}
				if hasFloor {
					want += walkFloor
					floors++
				}
				if got := c.need.Charge(); got != want {
					f.fatal("Charge = %d after look %d, which names %v, want %d. The floor of 199,680 is in that: %v. The look stops before IsBelow: %v, "+
						"or after its answer: %v. The walk has ended: %v (ADR 0068 §8, §13)", got, c.rounds, refs, want, hasFloor, isBefore, isAnswered,
						hasEnded)
				}

				if drops && !isDropped && asksWalk && reached == dropAt && !isChange {
					f.looksWith("a room that is too small, in the middle of a walk", c, want-1, change.ErrRoom)
					if got := c.need.Charge(); got != want {
						f.fatal("Charge = %d after ErrRoom, want %d as before (ADR 0068 §8)", got, want)
					}
					f.must(c.handle(change.ErrRoom))
					c.room = muchRoom
					clear(since)
					clear(given)
					isDropped, isBack = true, false
					continue
				}
				if drops && hasEnded && !endDropped {
					// The next looks lack the blocks of the root directory first, and then, in IsBelow, those of d and top.
					c.drop()
					clear(since)
					clear(given)
					endDropped = true
					continue
				}
				for _, r := range refs {
					p, err := f.store.Fetch(c.ctx, r)
					f.must(err)
					p = bytes.Clone(p)
					given[r] = weak.Make(&p[0])
					c.need.Got(r, p)
				}
			}
			if seenLive == 0 || floors < ancestors || !hasEnded || isDropped != drops || endDropped != drops {
				f.fatal("the test saw %d live blocks of the change and %d looks with the floor, the walk has ended: %v, there was a Drop in it: %v, and one "+
					"after it: %v, so the case shows nothing", seenLive, floors, hasEnded, isDropped, endDropped)
			}
			if drops && (endBefore == 0 || endAsking == 0 || endAnswered == 0) {
				f.fatal("after the Drop that follows the walk, %d looks stopped before IsBelow, %d lacked a block of d or top in it, and %d stopped after "+
					"its answer, want some of each, or the case does not show when the floor counts", endBefore, endAsking, endAnswered)
			}
			for r := range old {
				most := 1
				if drops {
					most = 3
					if slices.Contains(last, r) {
						most = 2
					}
				}
				if asks[r] < 1 || asks[r] > most {
					f.fatal("%d looks ask for %v, a block of the change, want from 1 to %d (ADR 0068 §3)", asks[r], r, most)
				}
			}
			for r, i := range walk {
				most := 1
				if drops && i == dropAt {
					most = 2
				}
				if asks[r] < 1 || asks[r] > most {
					f.fatal("%d looks ask for %v, on the way to ancestor %d, want from 1 to %d (ADR 0068 §3)", asks[r], r, i, most)
				}
			}

			f.finish(c)
			p := f.seal()
			for r := range old {
				if _, ok := p.z.Held(r); !ok {
					f.fatal("after Apply, the set does not hold %v, a block of the change (ADR 0068 §3)", r)
				}
			}
			for r, i := range walk {
				if _, ok := p.z.Held(r); ok {
					f.fatal("after Apply, the set holds %v, which only the walk to ancestor %d needed (ADR 0068 §3)", r, i)
				}
			}
			p.end()
			f.settle()
		})
	}
}

// TestNoFloorWithoutTheQuestion covers ADR 0068 §8 and §13: a run that ends without IsBelow has no floor,
// also if the Need has noted a walk that has not ended.
func TestNoFloorWithoutTheQuestion(t *testing.T) {
	w := newClimb(t, 10)
	f := w.f
	c := f.call(f.move(w.top, w.d)...)
	c.room = muchRoom
	f.waitsFor(c, w.node(w.chain[3]))
	way := nodeCharge(int64(nodeSlots)) + inodeCharge
	if got, want := c.need.Charge(), upperCharge(w.nodes)+3*way+walkFloor; got != want {
		f.fatal("Charge = %d in the middle of the walk, want %d, with the floor (ADR 0068 §8)", got, want)
	}

	// The same Need gets a step that changes only the record of d.
	other := f.call(setRecord(w.d, withMode(f.record(w.d), 0o750)))
	other.need, other.room = c.need, muchRoom
	f.must(other.prepare())
	if got, want := other.need.Charge(), 2*(upperCharge(w.nodes)+way)+objectCharge; got != want {
		f.fatal("Charge = %d after a run that ended without IsBelow, want %d, without the floor (ADR 0068 §8, §13)", got, want)
	}
	f.finish(other)
	f.settle()
}

// TestWalkGoesOn covers ADR 0068 §3 and §13: a seal, the end of a point, a giving back, and a SetRecord
// that keeps the parent do not change the number of moves. So the walk does not begin anew.
func TestWalkGoesOn(t *testing.T) {
	w := newClimb(t, 20)
	f := w.f
	touch := func(n inode.Number) {
		f.do(setRecord(n, withMode(f.record(n), 0o700+uint32(f.counter%8))))
	}
	var p *point
	acts := []func(){
		func() { touch(w.later) },
		func() { p = f.seal() },
		func() { p.end() },
		func() { touch(w.chain[0]) },
		func() { p = f.seal() },
		func() { touch(w.chain[1]) },
		func() { p.make(); p.giveBack() },
		func() { touch(w.d) },
	}
	c := f.call(f.move(w.top, w.d)...)
	c.room = muchRoom
	f.waitsFor(c, w.node(w.chain[3]))
	f.must(c.fetch())
	for {
		err := c.look()
		if err == nil {
			break
		}
		f.must(c.handle(err))
		if len(acts) > 0 {
			acts[0]()
			acts = acts[1:]
		}
	}
	if len(acts) > 0 {
		f.fatal("the walk ended before %d acts, so the case shows nothing", len(acts))
	}
	for i, n := range w.chain {
		for _, r := range []block.Ref{w.node(n), w.leaf(n)} {
			if c.asks[r] != 1 {
				f.fatal("%d looks ask for %v, on the way to ancestor %d, want 1, since nothing moved (ADR 0068 §3, §13)", c.asks[r], r, i)
			}
		}
	}
	f.finish(c)
	f.settle()
}

// TestDamagedParents covers ADR 0068 §13 and ADR 0065 §9: a chain of parents that does not end at the
// root directory is damage, and the walk finds that in few looks.
func TestDamagedParents(t *testing.T) {
	const outside = 9
	ends := func(f *filesystem, what string, d inode.Number, wrong ...inode.Number) {
		t.Helper()
		c := f.newCall(stepOf(isBelow(d, at(outside, 1))))
		_, err := c.run()
		var bad *inode.RecordError
		if !errors.Is(err, inode.ErrDamaged) || !errors.As(err, &bad) || bad.Rule != inode.RuleParent || !slices.Contains(wrong, bad.Number) {
			f.fatal("%s: IsBelow = %v after %d looks, want an *inode.RecordError with RuleParent for one of %v (ADR 0068 §13)", what, err, c.rounds,
				wrong)
		}
		if live, sealed := f.sets.Counts(); live != 0 || sealed != 0 {
			f.fatal("%s: the sets have %d and %d changes, want none", what, live, sealed)
		}
	}
	for _, length := range []uint64{1, 2, 5} {
		t.Run(fmt.Sprintf("a loop of %d", length), func(t *testing.T) {
			f := newFilesystem(t, slot, nil)

			// Two directories lead into the loop.
			parents := map[inode.Number]inode.Number{at(outside, 1): inode.Root, at(7, 1): at(8, 1), at(8, 1): at(1, 1)}
			var loop []inode.Number
			for i := range length {
				loop = append(loop, at(i+1, 1))
				parents[at(i+1, 1)] = at((i+1)%length+1, 1)
			}
			if length == 1 {
				// No Codec makes such a record, so it is forged. The parent is in the bytes 148 to 155.
				parents[loop[0]] = inode.Root
			}
			f.plant(parents, nil)
			if length == 1 {
				f.spoil(loop[0], func(raw *inode.Raw) { binary.BigEndian.PutUint64(raw[148:], uint64(loop[0])) })
			}
			ends(f, "d leads into the loop", at(7, 1), loop...)
			ends(f, "d is in the loop", loop[0], loop...)
		})
	}
	for name, parent := range map[string]inode.Number{"a free number": 200, "a file": fileB, "a number past the end": inode.MaxNumber} {
		t.Run(name+" as the parent", func(t *testing.T) {
			f := newFilesystem(t, slot, map[inode.Number]*builtFile{fileB: build(t, fullModel(slot, 200))})
			f.plant(map[inode.Number]inode.Number{at(outside, 1): inode.Root, at(1, 1): at(2, 1), at(2, 1): at(3, 1), at(3, 1): parent}, nil)
			ends(f, "an ancestor with "+name+" as its parent", at(1, 1), at(3, 1))
		})
	}
}

// TestLengthOnTheWay covers ADR 0068 §13: a block on the way to an ancestor that is longer than its
// parent says ends the call at the first look that has it.
func TestLengthOnTheWay(t *testing.T) {
	for _, tc := range []struct {
		name string
		more int
		ref  func(w *climb) block.Ref
	}{
		{"a block of the inode file", 256, func(w *climb) block.Ref { return w.leaf(w.chain[2]) }},
		{"a node", 40, func(w *climb) block.Ref { return w.node(w.chain[2]) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := newClimb(t, 5)
			f, r := w.f, tc.ref(w)
			p, err := f.store.Fetch(t.Context(), r)
			f.must(err)
			f.store.replace(r, append(bytes.Clone(p), make([]byte, tc.more)...))
			c := f.newCall(stepOf(isBelow(w.d, w.top)))
			c.room = muchRoom
			f.waitsFor(c, r)
			f.must(c.fetch())
			f.wantMalformed("the first look that has "+tc.name+" with "+fmt.Sprint(tc.more)+" bytes too many", c.look(), r)
		})
	}
}

// largest does one of the largest calls in the least B, and logs its Charge. Then the held blocks must be
// enough for a point.
func (f *filesystem) largest(least int64, step func(*change.Step) error) *call {
	f.t.Helper()
	c := f.newCall(step)
	c.room = muchRoom
	f.must(c.prepare())
	charge := c.need.Charge()
	f.t.Logf("Charge is %d", charge)
	if c.room != muchRoom || charge > muchRoom {
		f.fatal("the call needed a room of %d, and has a Charge of %d, want at most the least B, which is %d (ADR 0068 §8)", c.room, charge, muchRoom)
	}
	if charge < least {
		f.fatal("Charge = %d, want at least %d, or the call is not the large one of ADR 0068 §8", charge, least)
	}
	_, err := c.apply()
	f.must(err)
	if rise := c.after - c.before; rise > charge {
		f.fatal("Apply raises the live charge by %d, and Charge is %d (ADR 0068 §8)", rise, charge)
	}
	z := f.sets.Seal()
	if z == nil {
		f.fatal("Seal = nil after an Apply that changed something (ADR 0068 §13)")
	}
	f.must(f.pointOf(z).build())
	return c
}

// askedBeside checks that a call asked for the nodes with which those of these slots can join.
func (s *sparse) askedBeside(c *call) {
	s.f.t.Helper()
	for i := range s.alone {
		low, mid := s.lows[(i/nodeSlots)^1], s.mids[(i/midSlots)^1]
		if low == (block.Ref{}) || mid == (block.Ref{}) || c.asks[low] == 0 || c.asks[mid] == 0 {
			s.f.fatal("no look asks for a neighbour of slot %d at the levels 0 and 1, %v and %v, and zeros there let the nodes join (ADR 0064 §2)", i,
				low, mid)
		}
	}
}

// inTop is a record under child t of the top node of the inode file. Its block is far from both ends of
// its node.
func inTop(t, i uint64) inode.Number {
	return at(t*midSlots+100, i)
}

// withRoot is the record of a directory in the root directory.
func withRoot(root dir.Root) inode.Record {
	r := newDir(inode.Root)
	r.Dir = root
	return r
}

// TestLargestCallsWithFullNodes covers the table of the largest calls in ADR 0068 §8: each fits in the
// least B, with full nodes on all ways.
func TestLargestCallsWithFullNodes(t *testing.T) {
	const chunk = 1 << 20
	if least := budget.LeastLimit(chunk); least != muchRoom {
		t.Fatalf("the least B with chunks of 1 MiB is %d, want %d (ADR 0068 §8)", least, muchRoom)
	}
	touched := func(records map[inode.Number]inode.Record, n inode.Number) op {
		return setRecord(n, withMode(plain(records[n]), 0o711))
	}

	// rename moves x from one directory into another one, onto the name of y. If isAlone is true, the record
	// of y leaves a block of zeros. If isDir is true, x is a directory, and y an empty one. The new directory
	// is in one more directory, so the walk has an ancestor whose record it reads.
	rename := func(t *testing.T, isAlone, isDir bool) int64 {
		t.Helper()
		f := newFilesystem(t, chunk, nil)
		from, to, x, y, above := inTop(1, 0), inTop(2, 0), inTop(3, 0), inTop(4, 0), inTop(6, 0)
		fromRoot, old := f.denseDir("the old directory", x, isDir)
		toRoot, gone := f.denseDir("the new directory", y, isDir)
		inAbove := withRoot(toRoot)
		inAbove.Parent = above
		records := map[inode.Number]inode.Record{
			inode.Root: rootRecord(),
			from:       withRoot(fromRoot),
			to:         inAbove,
			x:          fileRecord(x, tree.Root{}),
			y:          fileRecord(y, tree.Root{}),
			above:      newDir(inode.Root),
		}
		kind := vfs.TypeReg
		if isDir {
			kind = vfs.TypeDir
			records[x], records[y] = newDir(from), newDir(to)
		}
		var alone []inode.Number
		if isAlone {
			alone = append(alone, y)
		} else {
			fill(records, blockOf(y), 1, 10)
		}
		s := f.sparseInodes(records, alone...)
		f.useInodes(s.deep(topNodes))

		ops := []op{lookup(from, old), lookup(to, gone)}
		moved := touched(records, x)
		if isDir {
			ops = append(ops, isBelow(to, x))
			moved.record.Parent = to
		}
		ops = append(ops, unlink(from, old), linkAs(to, gone, x, kind), free(y, to), moved, touched(records, from), touched(records, to))
		c := f.largest(4_700_000, stepOf(ops...))
		s.askedBeside(c)
		walked := c.asks[block.Ref{Kind: seal.KindInodeFile, Name: s.real[blockOf(above)]}]
		if (walked > 0) != isDir {
			f.fatal("%d looks ask for the record of the ancestor, and the step asks IsBelow: %v (ADR 0068 §3)", walked, isDir)
		}
		return c.need.Charge()
	}
	for _, isAlone := range []bool{false, true} {
		t.Run(fmt.Sprintf("a RENAME onto a name, whose record leaves a block of zeros: %v", isAlone), func(t *testing.T) {
			rename(t, isAlone, false)
		})
	}
	t.Run("a RENAME of a directory onto an empty one", func(t *testing.T) {
		// It changes as many blocks, objects and names as one of a file. The walk has ended, so it has no floor.
		if file, moved := rename(t, false, false), rename(t, false, true); moved != file {
			t.Fatalf("Charge is %d for a directory and %d for a file, want the same (ADR 0068 §8)", moved, file)
		}
	})

	t.Run("a CREATE that splits a leaf and two nodes, and makes the inode file longer", func(t *testing.T) {
		f := newFilesystem(t, chunk, nil)
		d := inTop(1, 0)
		root, _ := f.fullDir("the directory", f.newNumber())
		records := map[inode.Number]inode.Record{inode.Root: rootRecord(), d: withRoot(root)}

		// No number is free in the block of the directory, nor in the last one.
		end := topNodes * midSlots
		fill(records, blockOf(d), 0, inode.PerBlock)
		fill(records, end-1, 0, inode.PerBlock)
		f.useInodes(f.sparseInodes(records).deep(topNodes))
		made, r := inode.Number(0), newFile()
		f.largest(2_350_000, func(s *change.Step) error {
			n, err := s.Create(d, r)
			if err != nil {
				return err
			}
			made = n
			return stepOf(link(d, longName(1, 1), n), touched(records, d))(s)
		})
		if blockOf(made) != end {
			f.fatal("the creation gets %d, want a number in block %d, which makes the inode file longer (ADR 0065 §7)", made, end)
		}
	})

	t.Run("a REMOVE that joins at each level", func(t *testing.T) {
		f := newFilesystem(t, chunk, nil)
		d, y := inTop(1, 0), inTop(4, 0)
		root, name, joined := f.joiningDir("the directory", y)
		records := map[inode.Number]inode.Record{inode.Root: rootRecord(), d: withRoot(root), y: fileRecord(y, tree.Root{})}
		s := f.sparseInodes(records, y)
		f.useInodes(s.deep(topNodes))
		c := f.largest(2_300_000, stepOf(lookup(d, name), unlink(d, name), free(y, d), touched(records, d)))
		s.askedBeside(c)
		for level, r := range joined {
			if c.asks[r] == 0 {
				f.fatal("no look asks for %v, the neighbour of level %d in the directory, and the removal lets the two join (ADR 0066 §11)", r, level)
			}
		}
	})

	// inFile makes the tree of a sparse the data of a file, whose record is under full nodes.
	inFile := func(f *filesystem, root tree.Root) (inode.Number, op) {
		n := inTop(1, 0)
		records := map[inode.Number]inode.Record{inode.Root: rootRecord(), n: fileRecord(n, root)}
		f.useInodes(f.sparseInodes(records).deep(topNodes))
		return n, touched(records, n)
	}

	t.Run("a WRITE past the old end and over the border of two slots", func(t *testing.T) {
		f := newFilesystem(t, chunk, nil)
		const tops = 1001
		s := f.newSparse(chunk, "the file")
		s.last = 1000
		s.chunk(seal.KindData, tops*midSlots-1, someBytes(1, s.last))
		n, touch := inFile(f, s.deep(tops))
		f.largest(4_200_000, stepOf(write(n, topNodes*midSlots*chunk-400<<10, someBytes(2, chunk)), touch))
	})

	t.Run("a WRITE of zeros over the border of two slots", func(t *testing.T) {
		f := newFilesystem(t, chunk, nil)
		s := f.newSparse(chunk, "the file")

		// Each of the two chunks has data only in the half that the zeros go over.
		border := 2 * midSlots
		half := make([]byte, chunk/2)
		s.chunk(seal.KindData, border-1, append(bytes.Clone(half), someBytes(1, chunk/2)...))
		s.chunk(seal.KindData, border, append(someBytes(2, chunk/2), half...))
		s.alone[border-1], s.alone[border] = true, true
		n, touch := inFile(f, s.deep(topNodes))
		s.askedBeside(f.largest(3_200_000, stepOf(write(n, border*chunk-chunk/2, make([]byte, chunk)), touch)))
	})
}

// TestNoStepMakesALoop covers ADR 0068 §13: a directory gets another parent only if IsBelow has given
// false for just that move in the same run.
func TestNoStepMakesALoop(t *testing.T) {
	t.Run("without the question", func(t *testing.T) {
		f := fewDirs(t)
		f.refused("a SetRecord with another parent", stepOf(f.parentOf(dirB, dirE)), change.ErrInvalid)
		f.refused("the same, into the own subtree", stepOf(f.parentOf(dirA, dirC)), change.ErrInvalid)
		f.settle()
	})
	t.Run("after the answer true", func(t *testing.T) {
		f := fewDirs(t)
		f.refused("a move into the own subtree", afterAsking(dirC, dirA, f.parentOf(dirA, dirC)), change.ErrInvalid)
		f.settle()
	})
	t.Run("after the answer false, for another move", func(t *testing.T) {
		f := fewDirs(t)
		f.refused("d into top", afterAsking(dirE, dirB, f.parentOf(dirE, dirB)), change.ErrInvalid)
		f.refused("top into another directory", afterAsking(dirE, dirB, f.parentOf(dirB, inode.Root)), change.ErrInvalid)
		f.refused("a third directory into d", afterAsking(dirE, dirB, f.parentOf(dirC, dirE)), change.ErrInvalid)
		f.settle()
	})
	t.Run("after the answer false, and after the move", func(t *testing.T) {
		f := fewDirs(t)
		moved := f.move(dirB, dirE)
		f.refused("d into top, after the move", stepOf(append(slices.Clone(moved), f.parentOf(dirE, dirB))...), change.ErrInvalid)
		f.refused("top back into its old parent", stepOf(append(slices.Clone(moved), setRecord(dirB, f.record(dirB)))...), change.ErrInvalid)

		// The same question again gives false, and the parent of that moment needs none.
		again := moved[len(moved)-1]
		again.record = withMode(again.record, 0o750)
		f.do(append(moved, isBelow(dirE, dirB), again)...)
		if got := f.sets.ViewObject(dirB).Record.Parent; got != dirE {
			f.fatal("after the move the parent is %d, want %d (ADR 0068 §13)", got, dirE)
		}
		f.settle()
	})
	t.Run("with a new directory", func(t *testing.T) {
		f := fewDirs(t)
		r := newDir(dirE)
		for _, isTop := range []bool{false, true} {
			f.refused(fmt.Sprintf("IsBelow with a directory of the same run, as top: %v", isTop), func(s *change.Step) error {
				n, err := s.Create(dirE, r)
				if err != nil {
					return err
				}
				if isTop {
					_, err = s.IsBelow(dirA, n)
				} else {
					_, err = s.IsBelow(n, dirA)
				}
				return err
			}, change.ErrInvalid)
		}
		c := f.call(create(dirE, r), linkAs(dirE, "new", created, vfs.TypeDir))
		f.finish(c)
		for _, b := range []boundary{nothing, sealOnly} {
			f.cross(b)
			f.answers(c.made, dirE, true)
			f.answers(c.made, dirA, false)
			f.answers(dirA, c.made, false)
		}
		f.do(f.move(dirA, c.made)...)
		f.answers(dirC, c.made, true)
		f.settle()
	})
	t.Run("with the same parent", func(t *testing.T) {
		f := fewDirs(t)
		f.do(setRecord(dirB, withMode(f.record(dirB), 0o710)))
		f.do(f.move(dirB, dirE)...)
		f.do(setRecord(dirB, withMode(f.record(dirB), 0o720)))
		f.seal()
		f.do(setRecord(dirB, withMode(f.record(dirB), 0o730)))
		f.settle()
	})
	t.Run("a step that hides an error", func(t *testing.T) {
		f := fewDirs(t)
		hidden := f.parentOf(dirB, dirE)
		c := f.call(f.touchFile())
		inner := c.step
		c.step = func(s *change.Step) error {
			switch err := hidden.do(s); {
			case err == nil:
				c.wrong = errors.New("SetRecord with another parent = nil without a question, want ErrInvalid (ADR 0068 §13)")
			case !errors.Is(err, change.ErrInvalid):
				return err
			}
			return inner(s)
		}
		f.finish(c)
		f.verify(true)
		f.refused("a step that hides an error of IsBelow", func(s *change.Step) error {
			if _, err := s.IsBelow(fileB, dirA); errors.Is(err, change.ErrAgain) {
				return err
			}
			return nil
		}, change.ErrInvalid)
		f.settle()
	})
	for _, applies := range []bool{false, true} {
		t.Run(fmt.Sprintf("an answer of an earlier run, and then Apply: %v", applies), func(t *testing.T) {
			f := fewDirs(t)
			c := f.call(f.move(dirB, dirE)...)
			c.room = muchRoom
			f.must(c.prepare())

			// The same Need has the answer false for just this move, and the next run does not ask.
			c.step = stepOf(f.parentOf(dirB, dirE))
			f.still("a SetRecord without a question, after a run with one", func() {
				err := error(nil)
				if applies {
					_, err = c.apply()
				} else {
					err = c.look()
				}
				if !errors.Is(err, change.ErrInvalid) {
					f.fatal("a run that moves a directory and does not ask = %v, want ErrInvalid, since the answer is of an earlier run (ADR 0068 §13)", err)
				}
			})
			c.drop()
			f.settle()
		})
	}
	t.Run("a swap of two names, in two runs", func(t *testing.T) {
		// dirC is below dirB. The step moves what has the name of dirE into dirC, and gets dirB after the swap.
		f := newFilesystem(t, slot, nil)
		f.plant(map[inode.Number]inode.Number{dirA: inode.Root, dirB: dirA, dirE: dirA, dirC: dirB}, nil)
		n, o := f.nameOf(dirE), f.nameOf(dirB)
		last := inode.Number(0)
		c := f.newCall(func(s *change.Step) error {
			e, ok, err := s.Lookup(dirA, n)
			if err != nil {
				return err
			}
			if !ok {
				return errOwn
			}
			last = inode.Number(e.Number)
			if err := stepOf(isBelow(dirC, last), unlink(dirA, n), linkAs(dirC, n, last, vfs.TypeDir))(s); err != nil {
				return err
			}
			at, ok, err := s.Object(last)
			if err != nil {
				return err
			}
			if !ok {
				return errOwn
			}
			at.Record.Parent = dirC
			return s.SetRecord(last, at.Record)
		})
		c.room = muchRoom
		f.must(c.prepare())
		f.do(linkAs(dirA, n, dirB, vfs.TypeDir), linkAs(dirA, o, dirE, vfs.TypeDir))
		f.goesAgain("a step that now asks for another pair", c)
		f.endsBelow("a step that now moves a directory into its own subtree", c)
		if last != dirB {
			f.fatal("the last run found %d, want %d, which has the name after the swap", last, dirB)
		}
		f.settle()
	})
}

// mover is a move on its way in a random history.
type mover struct {
	c       *call
	n, to   inode.Number
	isReady bool // its last look lacked nothing
	moves   int  // how many moves there were at that look
}

// moveHistory is a random history of moves. The filesystem has the parent of each directory.
type moveHistory struct {
	f       *filesystem
	rng     *rand.Rand
	dirs    []inode.Number
	waiting []*mover
	moves   int

	// sealed has the parents that the sealed set has. twoParents counts the answers for a chain in which a
	// directory had another parent there than in the live set.
	sealed     map[inode.Number]inode.Number
	twoParents int

	done, refused, again int
}

// passed counts an answer, by the chain at that moment.
func (h *moveHistory) passed(m *mover) {
	h.f.t.Helper()
	for at := m.to; at != m.n && at != inode.Root; {
		parent := h.f.record(at).Parent
		if sealed, ok := h.sealed[at]; ok && sealed != parent {
			h.twoParents++
			return
		}
		at = parent
	}
}

// begin begins a move. No other one on its way moves the same directory.
func (h *moveHistory) begin() {
	f := h.f
	f.t.Helper()
	n, to := h.dirs[h.rng.IntN(len(h.dirs))], h.dirs[h.rng.IntN(len(h.dirs))]
	if h.rng.IntN(4) == 0 {
		// The target is often below what moves.
		to = n
		for n != inode.Root && h.rng.IntN(3) > 0 {
			n = f.record(n).Parent
		}
	}
	isBusy := slices.ContainsFunc(h.waiting, func(m *mover) bool { return m.n == n })
	if n == inode.Root || isBusy || f.record(n).Parent == to {
		return
	}
	f.note("a move of %d into %d begins", n, to)
	c := f.call(f.move(n, to)...)
	c.room, c.limit = muchRoom, 1000
	h.waiting = append(h.waiting, &mover{c: c, n: n, to: to})
}

// goOn does one look or the Apply of a move. It takes a move that has ended off the list.
func (h *moveHistory) goOn(m *mover) {
	f, c := h.f, m.c
	f.t.Helper()
	end := func() { h.waiting = slices.DeleteFunc(h.waiting, func(o *mover) bool { return o == m }) }
	if !m.isReady {
		err := c.look()
		f.must(c.wrong)
		switch {
		case err == nil:
			m.isReady, m.moves = true, h.moves
			h.passed(m)
		case errors.Is(err, errBelow):
			h.passed(m)
			f.note("the move of %d into %d is refused", m.n, m.to)
			c.drop()
			h.refused++
			end()
		default:
			f.must(c.handle(err))
		}
		return
	}
	_, err := c.apply()
	f.must(c.wrong)
	if hasMoved := m.moves != h.moves; hasMoved {
		if !errors.Is(err, change.ErrAgain) {
			f.fatal("Apply of the move of %d into %d = %v, and there was another move since its last look, want ErrAgain (ADR 0068 §3)", m.n, m.to, err)
		}
		h.again++
	}
	if err != nil {
		m.isReady = false
		f.must(c.handle(err))
		return
	}
	if f.liesBelow(m.to, m.n) {
		f.fatal("the move of %d into %d succeeds, and the target is below the directory (ADR 0068 §3)", m.n, m.to)
	}
	f.note("the move of %d into %d is done", m.n, m.to)
	f.applied(c)
	h.moves++
	h.done++
	end()
	for _, d := range h.dirs {
		f.liesBelow(d, inode.Root)
	}
}

// movePoint takes the point one step on.
func (h *moveHistory) movePoint() {
	f := h.f
	f.t.Helper()
	switch p := f.running; {
	case p == nil:
		if p = f.seal(); p == nil {
			return
		}
		for _, s := range p.z.Records() {
			if s.HasRecord {
				h.sealed[s.Number] = s.Record.Parent
			}
		}
	case !p.built:
		p.make()
	case h.rng.IntN(4) == 0:
		p.giveBack()
		clear(h.sealed)
	default:
		p.end()
		clear(h.sealed)
	}
}

// TestRandomMoves covers ADR 0068 §3 and §14: random moves, of which two are on their way at the same
// time, with seals, points and LetGo between their looks. No chain of parents ever has a loop.
func TestRandomMoves(t *testing.T) {
	const runs, acts, count = 4, 600, 30
	done, refused, again, twoParents := 0, 0, 0, 0
	for i := range uint64(runs) {
		rng := rand.New(rand.NewPCG(moveSeed, i))
		f := newFilesystem(t, slot, nil)
		f.name = fmt.Sprintf("seed %d, history %d", moveSeed, i)
		h := &moveHistory{f: f, rng: rng, dirs: []inode.Number{inode.Root}, sealed: make(map[inode.Number]inode.Number)}
		parents := make(map[inode.Number]inode.Number)
		for j := range uint64(count) {
			n := at(j/6, 10+j%6)
			parents[n] = h.dirs[rng.IntN(len(h.dirs))]
			h.dirs = append(h.dirs, n)
		}
		f.plant(parents, nil)
		for range acts {
			switch rng.IntN(10) {
			case 0:
				h.movePoint()
			case 1:
				f.letGo()
			case 2, 3:
				if len(h.waiting) < 2 {
					h.begin()
				}
			default:
				if len(h.waiting) > 0 {
					h.goOn(h.waiting[rng.IntN(len(h.waiting))])
				}
			}
		}
		for len(h.waiting) > 0 {
			h.goOn(h.waiting[0])
		}
		f.settle()
		done, refused, again, twoParents = done+h.done, refused+h.refused, again+h.again, twoParents+h.twoParents
	}
	t.Logf("%d moves succeeded, %d were refused, and %d had to walk again. %d answers were for a chain with a directory that had two different "+
		"parents in the two sets", done, refused, again, twoParents)
	if done == 0 || refused == 0 || again == 0 {
		t.Errorf("seed %d: %d moves succeeded, %d were refused, and %d had to walk again, want some of each, or the test shows nothing", moveSeed, done,
			refused, again)
	}
}

// The directories of TestTargetIsAnotherDirectory. targetP is the target of the move of movedN. Its block
// also has inMoved, which is in movedN, and beside, which is in the root directory.
var (
	movedN  = at(1, 1)
	targetP = at(3, 0)
	inMoved = at(3, 1)
	beside  = at(3, 2)
	spare   = at(3, 3)
	middle1 = at(4, 1)
	middle2 = at(5, 1)
)

// withTarget is a filesystem with these directories. If isFresh is true, targetP is made in the live set,
// in beside. Else it is stored, in the directory parent. No other number of its block is free, but for
// spare if isFresh is true.
func withTarget(t *testing.T, isFresh bool, parent inode.Number) *filesystem {
	t.Helper()
	f := newFilesystem(t, slot, nil)
	parents := map[inode.Number]inode.Number{movedN: inode.Root, inMoved: movedN, beside: inode.Root, middle1: middle2, middle2: inode.Root}
	others := make(map[inode.Number]inode.Record)
	first := uint64(3)
	if isFresh {
		first = 4
	} else {
		parents[targetP] = parent
	}
	fill(others, 3, first, inode.PerBlock)
	f.plant(parents, others)
	if isFresh {
		c := f.call(create(beside, newDir(beside)), linkAs(beside, "target", created, vfs.TypeDir))
		c.room = muchRoom
		f.finish(c)
		f.wantNumber("at the beginning", c.made, targetP)
	}
	return f
}

// replaceTarget removes targetP, and makes directories in d until one gets that number.
func (f *filesystem) replaceTarget(isFresh bool, d inode.Number) {
	f.t.Helper()
	parent := f.record(targetP).Parent
	f.do(unlink(parent, f.nameOf(targetP)), free(targetP, parent))
	if isFresh {
		// The placer learns the block anew, and the number was never stored.
		f.avoid(spare)
	} else {
		f.point()
	}
	const most = 4
	for i := range most {
		c := f.call(create(d, newDir(d)), linkAs(d, fmt.Sprintf("again%d", i), created, vfs.TypeDir))
		c.room = muchRoom
		f.finish(c)
		if c.made == targetP {
			return
		}
		f.note("a new directory gets the number %d", c.made)
	}
	f.fatal("none of %d new directories gets the number %d again, so the case shows nothing (ADR 0065 §6, §7, ADR 0068 §13)", most, targetP)
}

// TestTargetIsAnotherDirectory covers ADR 0068 §3 and §13: between two runs the target is removed, and a
// new directory gets its number. Its generation differs, so the walk begins anew.
func TestTargetIsAnotherDirectory(t *testing.T) {
	for _, isFresh := range []bool{false, true} {
		t.Run(fmt.Sprintf("after the walk, below what moves, made in the live set: %v", isFresh), func(t *testing.T) {
			f := withTarget(t, isFresh, inode.Root)
			c := f.call(f.move(movedN, targetP)...)
			c.room = muchRoom
			f.must(c.prepare())
			f.replaceTarget(isFresh, inMoved)
			f.goesAgain("a move whose target is another directory", c)
			f.endsBelow("a move whose target is now below what it moves", c)
			f.settle()
		})
		t.Run(fmt.Sprintf("after the walk, beside what moves, made in the live set: %v", isFresh), func(t *testing.T) {
			f := withTarget(t, isFresh, inode.Root)
			c := f.call(f.move(movedN, targetP)...)
			c.room = muchRoom
			f.must(c.prepare())
			f.replaceTarget(isFresh, beside)
			f.goesAgain("a move whose target is another directory", c)
			f.finish(c)
			f.answers(inMoved, targetP, true)
			f.settle()
		})
		t.Run(fmt.Sprintf("another mode of the target, made in the live set: %v", isFresh), func(t *testing.T) {
			f := withTarget(t, isFresh, inode.Root)
			c := f.call(f.move(movedN, targetP)...)
			c.room = muchRoom
			f.must(c.prepare())
			f.do(setRecord(targetP, withMode(f.record(targetP), 0o705)))
			if _, err := c.apply(); err != nil {
				f.fatal("Apply after a SetRecord of the target that keeps its parent = %v, want nil at once (ADR 0068 §3)", err)
			}
			f.applied(c)
			f.settle()
		})
	}
	t.Run("in the middle of the walk", func(t *testing.T) {
		f := withTarget(t, false, middle1)
		c := f.call(f.move(movedN, targetP)...)
		c.room = muchRoom
		f.waitsFor(c, f.inodeRef(blockOf(middle2)))
		f.replaceTarget(false, inMoved)
		f.must(c.fetch())
		f.endsBelow("a move whose target was replaced while it waited", c)
		f.settle()
	})
}

// TestChargeOfALackedNode covers ADR 0068 §8 and §13: a look that lacks a node below a node of a directory
// charges it with the length that its number of children gives, and not with a full block.
func TestChargeOfALackedNode(t *testing.T) {
	const children, besides = 700, 900
	f := newFilesystem(t, slot, nil)
	s := f.newSparse(0, "the directory")
	lower := cut(lowerHalf, 512, children-512)
	names := longNames(lower[0], leafNames)
	node := s.branch(1, lowerHalf, lower, s.leafOf(lower[0], f.newNumber(), names))
	other := s.branch(1, upperHalf, cut(upperHalf, 512, besides-512))
	f.stock(map[inode.Number]inode.Record{dirA: withRoot(dirOver(s.branch(2, dir.Whole(), []dir.Range{lowerHalf, upperHalf}, node, other), 2))})

	c := f.newCall(stepOf(unlink(dirA, names[0])))
	charge := int64(0)
	f.eachLook(c, func() {
		if slices.Contains(c.need.Refs(), block.Ref{Kind: seal.KindIndirect, Name: node.Name}) && charge == 0 {
			charge = c.need.Charge()
		}
	})

	// The block with the record and the top node with two children are here by then.
	length := int64(16 + 52*children)
	want := inodeCharge + 8*(16+52*2) + kib + length + kib + 7*length
	if charge != want {
		f.fatal("Charge = %d at the first look that lacks a node with %d children, want %d (ADR 0068 §8)", charge, children, want)
	}
}
