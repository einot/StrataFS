package change_test

// Histories of steps, seals and points, part P5a of ADR 0068: of §14 the tests 2 and 12, for
// files. Each history runs against plain bytes, and each point gets only held blocks.

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"math/rand/v2"
	"runtime"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"strata/internal/change"
	"strata/internal/inode"
	"strata/internal/tree"
)

const (
	// historySeed is the seed of the random histories. Each history has a stream of its own.
	historySeed = 68_050

	// histories and shortHistories are how many of them run.
	histories      = 200
	shortHistories = 48

	// historyGroups is the number of groups that run at the same time.
	historyGroups = 8

	// halvesSize is the size of the files of halves and of alternate.
	halvesSize = 2 * nodeSlots * slot
)

// The numbers of the files. The records of fileA and fileB are in one block of the inode file.
// Each of the others is in a block of its own.
const (
	fileA inode.Number = 2
	fileB inode.Number = 3
	fileC inode.Number = 300
	fileD inode.Number = 600
	fileE inode.Number = 900
)

// halves is a file whose two nodes have 820 entries each. Together they have 1,639, since one
// hole goes over the border. With zeros in slot 818 they have 1,638, and join.
func halves() *model {
	return newModel(slot, halvesSize, run{0, 819}, run{2457, 3276})
}

// alternate is a file whose first node has 1,000 entries, chunks and holes in turn, and whose
// second one is full. A cut to 2,276 slots leaves 638 entries in that, and the two join.
func alternate() *model {
	runs := []run{{nodeSlots, 2 * nodeSlots}}
	for i := uint64(0); i < 1000; i += 2 {
		runs = append(runs, run{i, i + 1})
	}
	return newModel(slot, halvesSize, runs...)
}

// twoNodes is a file of 1,700 slots without a hole. Its second node has 62 entries.
func twoNodes() *model {
	return fullModel(slot, 1700*slot)
}

// seen counts what the points of the random histories had.
type seen struct {
	points, back, joins, holes, zeros, parts atomic.Int64
}

// count adds the files of a point that has its trees.
func (s *seen) count(p *point) {
	s.points.Add(1)
	for _, file := range p.files {
		// Both nodes still have something, and one is enough now.
		if file.old.Depth == 2 && file.next.Depth == 1 && file.edit.Keep > nodeSlots*slot {
			s.joins.Add(1)
		}
		if file.next.Size > tree.InlineSize && file.next.Used < file.next.Size {
			s.holes.Add(1)
		}
		if slices.ContainsFunc(file.edit.Chunks, func(c tree.Chunk) bool { return allZero(c.Data) }) {
			s.zeros.Add(1)
		}
	}
}

// history is one random history.
type history struct {
	f    *filesystem
	rng  *rand.Rand
	seen *seen

	// waiting is a call that stopped between two looks, or before its Apply.
	waiting *call

	// joining is an op that joins the two nodes of fileD, or nil. It comes early and one time.
	joining *op
}

// op is a random call of Write or Resize on a file of this size. In a large file, most are near
// the borders and the end.
func (h *history) op(n inode.Number, size uint64) op {
	rng := h.rng
	if n == fileD && h.joining != nil && rng.IntN(2) == 0 {
		o := *h.joining
		h.joining = nil
		return o
	}
	slots := (size + slot - 1) / slot
	large := slots > smallFile
	pick := func() uint64 {
		switch {
		case slots == 0:
			return 0
		case large:
			near := []uint64{0, 816, nodeSlots - 2, 2455, slots - 4, rng.Uint64N(slots)}
			return min(near[rng.IntN(len(near))]+rng.Uint64N(4), slots-1)
		}
		return rng.Uint64N(slots)
	}
	switch k := rng.IntN(20); {
	case k < 5:
		return write(n, pick()*slot+rng.Uint64N(slot), someBytes(rng.Uint64(), 1+rng.Uint64N(3000)))
	case k < 8:
		return write(n, pick()*slot, someBytes(rng.Uint64(), (1+rng.Uint64N(2))*slot))
	case k < 10:
		before := 1 + rng.Uint64N(2000)
		return write(n, (pick()+1)*slot-before, someBytes(rng.Uint64(), before+1+rng.Uint64N(slot+2000)))
	case k < 14:
		if large && rng.IntN(2) == 0 {
			return write(n, 818*slot, make([]byte, slot))
		}
		if rng.IntN(4) == 0 {
			return write(n, pick()*slot+rng.Uint64N(slot), make([]byte, 1+rng.Uint64N(2*slot)))
		}
		return write(n, pick()*slot, make([]byte, (1+rng.Uint64N(3))*slot))
	case k < 15:
		return write(n, size+rng.Uint64N(3*slot), someBytes(rng.Uint64(), 1+rng.Uint64N(3000)))
	case k < 17:
		switch {
		case size == 0:
			return resize(n, 1+rng.Uint64N(3*slot))
		case size > 2276*slot && rng.IntN(2) == 0:
			return resize(n, 2276*slot)
		case large:
			return resize(n, size-1-rng.Uint64N(20*slot))
		}
		return resize(n, rng.Uint64N(size))
	case k < 18:
		return resize(n, size+1+rng.Uint64N(3*slot))
	case k < 19:
		if large && rng.IntN(4) != 0 {
			return resize(n, nodeSlots*slot+rng.Uint64N(8*slot))
		}
		if rng.IntN(2) == 0 {
			return resize(n, 0)
		}
		return resize(n, 1+rng.Uint64N(200))
	}
	if rng.IntN(2) == 0 {
		return write(n, rng.Uint64N(size+slot), nil)
	}
	return resize(n, size)
}

// ops is a random step of 1 to 3 calls, often on one file.
func (h *history) ops() []op {
	numbers := []inode.Number{fileA, fileB, fileC, fileD}
	sizes := make(map[inode.Number]uint64)
	n := numbers[h.rng.IntN(len(numbers))]
	var ops []op
	for range 1 + h.rng.IntN(3) {
		if h.rng.IntN(3) == 0 {
			n = numbers[h.rng.IntN(len(numbers))]
		}
		if _, ok := sizes[n]; !ok {
			sizes[n] = h.f.models[n].size
		}
		o := h.op(n, sizes[n])
		sizes[n] = o.after(sizes[n])
		ops = append(ops, o)
	}
	return ops
}

// callInParts begins a call and stops it after a few looks, or takes the waiting one to its end.
func (h *history) callInParts() {
	f := h.f
	f.t.Helper()
	if c := h.waiting; c != nil {
		h.waiting = nil
		f.note("the waiting step goes on: %v", c.ops)
		f.finish(c)
		return
	}
	c := f.call(h.ops()...)
	looks := 1 + h.rng.IntN(6)
	f.note("a step that stops after at most %d looks: %v", looks, c.ops)
	for range looks {
		err := c.look()
		if err == nil {
			break
		}
		f.must(c.handle(err))
	}
	h.waiting = c
}

// movePoint takes the point one step on.
func (h *history) movePoint() {
	f := h.f
	f.t.Helper()
	p := f.running
	switch {
	case p == nil:
		if p = f.seal(); p == nil {
			return
		}
		p.between = func() {
			switch h.rng.IntN(12) {
			case 0:
				f.do(h.ops()...)
			case 1, 2:
				h.letGo()
			}
		}
	case !p.built && h.rng.IntN(8) != 0:
		p.make()
		h.seen.count(p)
	case !p.built || h.rng.IntN(4) == 0:
		p.giveBack()
		h.seen.back.Add(1)
	default:
		p.end()
	}
}

func (h *history) letGo() {
	h.f.letGo()
	h.seen.parts.Add(1)
}

// act does one random action, and then every file reads as its model.
func (h *history) act() {
	h.f.t.Helper()
	switch k := h.rng.IntN(20); {
	case k < 8:
		h.f.do(h.ops()...)
	case k < 11:
		h.callInParts()
	case k < 18:
		h.movePoint()
	default:
		h.letGo()
	}
	h.f.verify(false)
}

// startFiles are the files of a random history: fileA is inline, fileB has one chunk, fileC has
// a short last chunk and holes, and fileD is large.
func startFiles(t testing.TB, rng *rand.Rand, large *builtFile) map[inode.Number]*builtFile {
	t.Helper()
	size := 2*slot + 1 + rng.Uint64N(20*slot)
	var data []run
	for i := uint64(0); i <= size/slot; i++ {
		if rng.IntN(2) == 0 {
			data = append(data, run{i, i + 1})
		}
	}
	return map[inode.Number]*builtFile{
		fileA: build(t, fullModel(slot, rng.Uint64N(tree.InlineSize+1))),
		fileB: build(t, fullModel(slot, tree.InlineSize+1+rng.Uint64N(slot-tree.InlineSize))),
		fileC: build(t, newModel(slot, size, data...)),
		fileD: large,
	}
}

// TestRandomHistories covers ADR 0068 §1, §3 and §14, test 2, for files.
func TestRandomHistories(t *testing.T) {
	count := histories
	if testing.Short() {
		count = shortHistories
	}
	small := build(t, fullModel(slot, 9*slot+77))
	large := []*builtFile{build(t, halves()), build(t, alternate()), build(t, twoNodes())}

	// What joins the nodes of the first two. The calls copy the bytes.
	joins := []op{write(fileD, 818*slot, make([]byte, slot)), resize(fileD, 2276*slot)}
	var all seen
	t.Run("all", func(t *testing.T) {
		for group := range historyGroups {
			t.Run(fmt.Sprintf("group %d", group), func(t *testing.T) {
				t.Parallel()
				for id := group; id < count; id += historyGroups {
					rng := rand.New(rand.NewPCG(historySeed, uint64(id)))
					h := &history{rng: rng, seen: &all}

					// Each group has some large files.
					fourth, actions := small, 40
					if turn := id / historyGroups; turn%4 == 0 {
						kind := (group + turn/4) % len(large)
						fourth, actions = large[kind], 30
						if kind < len(joins) {
							h.joining = &joins[kind]
						}
					}
					f := newFilesystem(t, slot, startFiles(t, rng, fourth))
					f.name = fmt.Sprintf("seed %d, history %d", historySeed, id)
					h.f = f
					for range actions {
						h.act()
					}
					if h.waiting != nil {
						h.callInParts()
					}
					f.settle()
				}
			})
		}
	})
	t.Logf("seed %d, %d histories: %d points, %d given back, %d joins of two nodes, %d files with holes, %d with chunks of zeros, %d parts of LetGo",
		historySeed, count, all.points.Load(), all.back.Load(), all.joins.Load(), all.holes.Load(), all.zeros.Load(), all.parts.Load())
	for what, n := range map[string]*atomic.Int64{"a stored point": &all.points, "a point that is given back": &all.back,
		"a join of two nodes": &all.joins, "a hole": &all.holes, "a chunk of zeros": &all.zeros} {
		if n.Load() == 0 && !t.Failed() {
			t.Errorf("seed %d: no history had %s, so the test shows too little (ADR 0068 §14, test 2)", historySeed, what)
		}
	}
}

// TestHeldIsEnoughForJoins covers ADR 0068 §3 and §14, test 2: a step that joins two nodes
// comes while a point runs, and the next point finds each block held.
func TestHeldIsEnoughForJoins(t *testing.T) {
	large := map[string]*builtFile{"zeros": build(t, halves()), "a Resize": build(t, alternate())}
	joins := map[string]op{
		"zeros":    write(fileD, 818*slot, make([]byte, slot)),
		"a Resize": resize(fileD, 2276*slot),
	}
	for _, name := range []string{"zeros", "a Resize"} {
		for _, when := range []string{"after the seal", "after the trees are made", "after the end"} {
			for _, sealBetween := range []bool{false, true} {
				t.Run(fmt.Sprintf("%s, %s, a seal between two parts: %v", name, when, sealBetween), func(t *testing.T) {
					t.Parallel()
					empty := build(t, fullModel(slot, 0))
					f := newFilesystem(t, slot, map[inode.Number]*builtFile{fileA: empty, fileD: large[name]})

					// Both slots have data already, so no node gets another entry.
					f.do(write(fileD, 10*slot, someBytes(1, slot)), write(fileD, 2460*slot, someBytes(2, slot)))
					p := f.seal()
					if when == "after the seal" {
						f.do(joins[name])
					}
					p.make()
					if when == "after the trees are made" {
						f.do(joins[name])
					}
					if sealBetween {
						// More places than one part of LetGo judges.
						f.do(write(fileA, 0, someBytes(3, 1100*slot)))
					}
					p.end()
					if when == "after the end" {
						f.do(joins[name])
					}
					if sealBetween {
						if !f.letGo() {
							f.fatal("the first LetGo gives false, and the live set has more than 1,100 places, want true (ADR 0068 §3)")
						}
						p = f.seal()
						f.letGoAll()
						p.end()
					} else {
						f.letGoAll()
						p = f.point()
					}
					var all seen
					if all.count(p); all.joins.Load() != 1 {
						f.fatal("the second point joins no two nodes, so the case shows nothing (ADR 0064 §2)")
					}
					f.letGoAll()
					f.do(write(fileD, 5*slot+5, someBytes(4, 100)))
					f.settle()
				})
			}
		}
	}
}

// TestStepBetweenTwoPartsOfLetGo covers ADR 0068 §3, Letting go: a step that comes between two
// parts asks for a block that the first part did not mark. The next point still finds it held.
func TestStepBetweenTwoPartsOfLetGo(t *testing.T) {
	large := build(t, twoNodes())
	for _, tc := range []struct {
		many, one inode.Number
		seals     bool
	}{
		{fileE, fileA, false},
		{fileA, fileE, false},
		{fileE, fileA, true},
		{fileA, fileE, true},
	} {
		t.Run(fmt.Sprintf("many places in %d and one in %d, a seal before the last part: %v", tc.many, tc.one, tc.seals), func(t *testing.T) {
			t.Parallel()
			f := newFilesystem(t, slot, map[inode.Number]*builtFile{tc.many: build(t, fullModel(slot, 0)), tc.one: large})
			f.do(write(tc.one, 1650*slot, someBytes(1, slot)))
			p := f.seal()
			f.do(write(tc.many, 0, someBytes(2, 1100*slot)))
			p.end()
			if !f.letGo() {
				f.fatal("the first LetGo gives false, and the live set has more than 1,100 places, want true (ADR 0068 §3)")
			}

			// The way to this slot was made by the point, and no place of the live set needs it.
			c := f.call(write(tc.one, 1660*slot, someBytes(3, slot)))
			f.note("a step between two parts: %v", c.ops)
			f.finish(c)
			if c.fetches != 0 {
				f.fatal("the step between two parts fetches %d blocks, want none, since nothing is dropped before the last part (ADR 0068 §3)",
					c.fetches)
			}
			if tc.seals {
				p = f.seal()
				f.letGoAll()
				p.end()
			} else {
				f.letGoAll()
				f.point()
			}
			f.settle()
		})
	}
}

// TestZerosOfSeveralSteps covers ADR 0068 §3 and §14, test 2: no single step makes enough zeros
// for a join of two nodes, but three together do. The zeros of both sets must count, or the
// neighbour is not held at the point.
//
// The nodes have 1,638 and 400 entries. Each step makes 150 slots zeros. Missing takes away 2
// entries for each, so one step alone leaves 2,038 - 300 = 1,738, which do not fit in one node.
// The zeros are one hole at the end, so 1,638 - 450 + 1 + 400 = 1,589 entries are left.
func TestZerosOfSeveralSteps(t *testing.T) {
	const zeros = 150
	file := build(t, fullModel(slot, (nodeSlots+400)*slot))
	for _, tc := range []struct {
		name  string
		seal  int // the number of steps before the seal, or 0 for no seal
		fails bool
	}{
		{"all in one set", 0, false},
		{"one step is sealed", 1, false},
		{"two steps are sealed", 2, false},
		{"one step is sealed and given back", 1, true},
		{"two steps are sealed and given back", 2, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFilesystem(t, slot, map[inode.Number]*builtFile{fileD: file})
			for i := range 3 {
				f.do(write(fileD, (100+uint64(i)*zeros)*slot, make([]byte, zeros*slot)))
				if i+1 == tc.seal {
					f.seal()
				}
			}
			if p := f.running; p != nil {
				p.make()
				if tc.fails {
					p.giveBack()
				} else {
					p.end()
				}
			}
			f.letGoAll()
			var all seen
			if all.count(f.point()); all.joins.Load() != 1 {
				f.fatal("the last point joins no two nodes, so the case shows nothing (ADR 0064 §2)")
			}
			f.settle()
		})
	}
}

// TestLetGoSkipsNoPlace covers ADR 0068 §3, Letting go: the next part goes on where the last one
// ended. Only the last changed slot is under the second node. The run of changed slots has
// another length in each round, so in one round a part ends just before that slot.
func TestLetGoSkipsNoPlace(t *testing.T) {
	t.Parallel()
	first, last := uint64(600), uint64(640)
	if testing.Short() {
		first, last = 610, 618
	}
	f := newFilesystem(t, slot, map[inode.Number]*builtFile{fileB: build(t, fullModel(slot, 500)), fileD: build(t, twoNodes())})
	f.quiet = true
	for from := first; from <= last; from++ {
		f.history = nil
		f.name = fmt.Sprintf("the changed slots are %d to %d", from, nodeSlots)
		f.do(write(fileB, 0, someBytes(from, 10)))
		p := f.seal()

		// No slot gets the content that it has.
		var data []byte
		for i := from; i <= nodeSlots; i++ {
			data = append(data, content(slot, i+from)...)
		}
		f.do(write(fileD, from*slot, data))
		p.end()
		f.letGoAll()
		f.point()
		f.letGoAll()
	}
	f.settle()
}

// TestLetGoCountsOneSet covers ADR 0068 §3, After a seal: the letting go judges the sealed set
// with its own changes alone. With those of the live set, the second node would not be needed.
// If the write comes during the first point, no step marks the node after End.
func TestLetGoCountsOneSet(t *testing.T) {
	large := build(t, twoNodes())
	for _, during := range []bool{true, false} {
		for _, size := range []uint64{slot, 0} {
			t.Run(fmt.Sprintf("a Resize to %d, the write comes before End: %v", size, during), func(t *testing.T) {
				f := newFilesystem(t, slot, map[inode.Number]*builtFile{fileD: large})
				f.do(write(fileD, 1650*slot, someBytes(1, slot)))
				p := f.seal()
				if during {
					f.do(write(fileD, 1660*slot, someBytes(2, slot)))
				}
				p.end()
				if !during {
					f.do(write(fileD, 1660*slot, someBytes(2, slot)))
				}
				p = f.seal()
				f.do(resize(fileD, size))
				f.letGoAll()
				p.end()
				f.letGoAll()
				f.point()
				f.do(write(fileD, 3*slot, someBytes(3, 10)))
				f.settle()
			})
		}
	}
}

// wantErr checks what an apply that a test did itself gave.
func (f *filesystem) wantErr(what string, got, want error) {
	f.t.Helper()
	if !errors.Is(got, want) {
		f.fatal("%s: Apply = %v, want %v (ADR 0068 §3, §8)", what, got, want)
	}
}

// TestBlockIsDroppedBetweenTwoLooks covers ADR 0068 §3, Letting go: a step that had counted on
// a block finds it missing at its last look.
func TestBlockIsDroppedBetweenTwoLooks(t *testing.T) {
	file := build(t, fullModel(slot, 5*slot))
	for _, recordToo := range []bool{false, true} {
		for _, exact := range []bool{false, true} {
			for _, o := range []op{
				write(fileA, 1*slot, someBytes(5, slot)),
				write(fileA, 1*slot+100, someBytes(5, 200)),
				resize(fileA, 9*slot),
			} {
				t.Run(fmt.Sprintf("%v, the block of the record is dropped too: %v, a room of exactly Charge: %v", o, recordToo, exact), func(t *testing.T) {
					f := newFilesystem(t, slot, map[inode.Number]*builtFile{fileA: file, fileB: file})
					f.do(write(fileA, 1*slot, someBytes(1, slot)), write(fileA, 4*slot, someBytes(2, slot)))
					f.point()
					if !recordToo {
						// The record of fileB is in the same block, so the live set needs that block.
						f.do(write(fileB, 10, someBytes(3, 100)))
					}

					c := f.call(o)
					if !exact {
						c.room = muchRoom
					}
					f.note("the first look of %v", o)
					f.must(c.prepare())
					first := c.need.Charge()
					if exact {
						c.room = first
					}
					f.letGoAll()
					f.still("an Apply after its block was let go of", func() {
						_, err := c.apply()
						switch {
						case recordToo:
							// Without the record the step cannot run to its end. So the need is only that of
							// what it asked for so far.
							f.wantErr("the block of the record is gone", err, change.ErrAgain)
							if len(c.need.Refs()) == 0 {
								f.fatal("Refs is empty after ErrAgain, want the block of the record (ADR 0068 §3)")
							}
						case exact:
							f.wantErr("a room of exactly the earlier Charge", err, change.ErrRoom)
							if now := c.need.Charge(); now <= first {
								f.fatal("Charge was %d and is %d after ErrRoom, want the new need, which has the dropped block (ADR 0068 §8)", first, now)
							}
						default:
							f.wantErr("a room of 5 MiB", err, change.ErrAgain)
						}
					})
					f.finish(c)
					if exact && c.room <= first {
						f.fatal("the call ends with a room of %d, and had %d before its block was let go of, want more (ADR 0068 §8)", c.room, first)
					}
					f.settle()
				})
			}
		}
	}
}

// TestSteadyWork covers ADR 0068 §3 and §14, test 2: the held blocks do not grow over 1,000
// points. The work repeats after 10 points, so its charge does too.
func TestSteadyWork(t *testing.T) {
	t.Parallel()
	points := 1000
	if testing.Short() {
		points = 150
	}
	f := newFilesystem(t, slot, map[inode.Number]*builtFile{
		fileA: build(t, fullModel(slot, 20*slot+100)),
		fileB: build(t, fullModel(slot, 5000)),
		fileD: build(t, twoNodes()),
	})
	f.quiet, f.forget = true, true
	most := int64(0)
	for i := range points {
		if i%50 == 0 {
			f.verify(false)
			f.history = nil
		}
		at := uint64(i % 10)
		f.do(write(fileA, at*slot+10, someBytes(uint64(i), 3000)), write(fileB, at*100, someBytes(uint64(i), 50)))
		p := f.seal()
		f.do(write(fileD, (1650+at)*slot, someBytes(uint64(i), slot)))
		f.do(write(fileA, (19-at)*slot, someBytes(uint64(i), slot)))
		p.end()
		f.letGoAll()
		live, sealed := f.charge()
		if sealed != 0 {
			f.fatal("point %d: the sealed set is charged %d after its end, want 0 (ADR 0068 §8)", i, sealed)
		}
		if i < 30 {
			most = max(most, live)
		} else if live > most {
			f.fatal("point %d: the live set is charged %d after LetGo gave false, and at most %d in the first 30 points, want no growth "+
				"(ADR 0068 §3)", i, live, most)
		}
	}
	f.settle()
}

// boundary is what a test does between two steps.
type boundary uint8

const (
	nothing boundary = iota
	sealOnly
	storedPoint
	failedPoint
	boundaries
)

func (b boundary) String() string {
	return []string{"nothing", "a seal", "a stored point", "a point that is given back"}[b]
}

// cross does what b says. A point that runs already goes on.
func (f *filesystem) cross(b boundary) {
	f.t.Helper()
	p := f.running
	if p == nil && b != nothing {
		p = f.seal()
	}
	switch {
	case p == nil:
	case b == storedPoint:
		p.end()
	case b == failedPoint:
		p.make()
		p.giveBack()
	}
}

// TestNoCutByteReturns covers ADR 0068 §14, test 12: write, point, cut, growth, read, and a
// write of 1 byte, with each order of seals, stored points and failed points between them.
func TestNoCutByteReturns(t *testing.T) {
	const size = 3*slot + 77
	cases := []struct {
		name      string
		cut, grow op
	}{
		{"a cut inside a chunk, and a Resize", resize(fileA, slot+500), resize(fileA, 3*slot+100)},
		{"a cut inside a chunk, and growth inside it", resize(fileA, slot+500), resize(fileA, slot+900)},
		{"a cut inside a chunk, and a write far behind it", resize(fileA, slot+500), write(fileA, 3*slot+50, someBytes(9, 10))},
		{"a cut between two chunks, and a Resize", resize(fileA, slot), resize(fileA, 3*slot+100)},
	}
	if testing.Short() {
		cases = cases[:1]
	}
	file := build(t, fullModel(slot, size))
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			f := newFilesystem(t, slot, map[inode.Number]*builtFile{fileA: file})
			f.forget = true
			// Each of the 4 places has 4 choices.
			for i := range 256 {
				var order [4]boundary
				for k := range order {
					order[k] = boundary(i>>(2*k)) % boundaries
				}
				f.history = nil
				f.name = fmt.Sprintf("the order is %v", order)
				f.do(write(fileA, 0, someBytes(uint64(i), size)), resize(fileA, size))
				f.cross(order[0])
				f.do(tc.cut)
				f.cross(order[1])
				f.do(tc.grow)
				f.cross(order[2])
				f.do(write(fileA, slot+700, []byte{0x5a}))
				f.cross(order[3])
				f.settle()
			}
		})
	}
}

// TestFirstWriteOfASealedChunkWaits covers the fixed history of ADR 0068 §14, test 12: a first
// write copies a sealed chunk and waits, the point fails, a second step changes that chunk and
// is applied, and the first write goes on.
func TestFirstWriteOfASealedChunkWaits(t *testing.T) {
	file := build(t, fullModel(slot, 4*slot))
	last := build(t, fullModel(slot, 2*slot))
	for _, tc := range []struct {
		name   string
		file   *builtFile
		first  op
		second op
	}{
		{"a second write", file, write(fileA, slot+100, someBytes(2, 200)), write(fileA, slot+1000, someBytes(3, 100))},
		{"a second write over a part of the same bytes", file, write(fileA, slot+100, someBytes(2, 200)), write(fileA, slot+50, someBytes(3, 100))},
		{"a second write of the whole chunk", file, write(fileA, slot+100, someBytes(2, 200)), write(fileA, slot, someBytes(3, slot))},
		{"a cut behind the first write", last, write(fileA, slot+100, someBytes(2, 200)), resize(fileA, slot+500)},
		{"a cut before the first write", last, write(fileA, slot+3000, someBytes(2, 200)), resize(fileA, slot+500)},
	} {
		for _, sealsAgain := range []bool{true, false} {
			t.Run(fmt.Sprintf("%s, sealed again: %v", tc.name, sealsAgain), func(t *testing.T) {
				f := newFilesystem(t, slot, map[inode.Number]*builtFile{fileA: tc.file})
				f.do(write(fileA, slot+10, someBytes(1, slot-20)))
				p := f.seal()

				// A read in place of the first write.
				off, end := uint64(0), 5*slot
				view, moment := f.sets.ViewFile(fileA, off, end), f.models[fileA].clone()

				c := f.call(tc.first)
				f.note("the first look of %v", c.ops)
				f.must(c.prepare())
				p.make()
				p.giveBack()
				f.do(tc.second)
				if sealsAgain {
					f.seal()
					f.still("the first write, with a copy of another chunk than that of now", func() {
						if _, err := c.apply(); !errors.Is(err, change.ErrAgain) && !errors.Is(err, change.ErrRoom) {
							f.fatal("Apply = %v, want ErrAgain or ErrRoom (ADR 0068 §3)", err)
						}
					})
				}
				f.finish(c)
				if err := f.compare(view, fileA, moment, off, end); err != nil {
					f.fatal("the view from before the failed point: %v", err)
				}
				if f.running != nil {
					f.running.end()
				}
				f.settle()
				if err := f.compare(view, fileA, moment, off, end); err != nil {
					f.fatal("the view from before the failed point, after two more: %v", err)
				}
			})
		}
	}
}

// TestSealBetweenTwoLooks covers ADR 0068 §3 and §14, test 12: a seal comes between the two
// looks of a write to a part of a chunk of the live set. The write must copy the chunk now.
func TestSealBetweenTwoLooks(t *testing.T) {
	file := build(t, fullModel(slot, 4*slot))
	for _, exact := range []bool{false, true} {
		t.Run(fmt.Sprintf("a room of exactly Charge: %v", exact), func(t *testing.T) {
			f := newFilesystem(t, slot, map[inode.Number]*builtFile{fileA: file})
			f.do(write(fileA, slot, someBytes(1, slot)))
			c := f.call(write(fileA, slot+100, someBytes(2, 200)))
			if !exact {
				c.room = muchRoom
			}
			f.note("the first look of %v", c.ops)
			f.must(c.prepare())
			first := c.need.Charge()
			if exact {
				c.room = first
			}
			p := f.seal()
			f.still("an Apply after a seal", func() {
				_, err := c.apply()
				if exact {
					f.wantErr("a room of exactly the earlier Charge", err, change.ErrRoom)
					if now := c.need.Charge(); now <= first {
						f.fatal("Charge was %d and is %d after ErrRoom, want the new need, which has a copy (ADR 0068 §8)", first, now)
					}
				} else {
					f.wantErr("a room of 5 MiB", err, change.ErrAgain)
				}
			})
			f.finish(c)
			p.end()
			f.settle()
		})
	}
}

// wantPlain checks the fields of a view that no change of P5a sets.
func (f *filesystem) wantPlain(what string, v change.ObjectView) {
	f.t.Helper()
	if v.IsNew || v.IsGone || v.HasRecord || v.Record != (inode.Record{}) || v.Bytes != 0 || v.Count != 0 {
		f.fatal("%s: the view has IsNew %v, IsGone %v, HasRecord %v, Bytes %d, Count %d and the Record %+v, want all zero (ADR 0068 §13)", what,
			v.IsNew, v.IsGone, v.HasRecord, v.Bytes, v.Count, v.Record)
	}
	if v.Root != f.root {
		f.fatal("%s: the Root of the view is %+v, want the stored root %+v (ADR 0068 §1)", what, v.Root, f.root)
	}
}

// TestViewsKeepTheirMoment covers ADR 0068 §1, One view, and §14, test 12: a view that was
// taken before a write, a seal, an End or a GiveBack gives the bytes of its moment after it.
func TestViewsKeepTheirMoment(t *testing.T) {
	file := build(t, fullModel(slot, 6*slot+100))
	const end = 12 * slot
	for _, event := range []string{"a write", "a seal", "an End", "a GiveBack"} {
		t.Run(event, func(t *testing.T) {
			f := newFilesystem(t, slot, map[inode.Number]*builtFile{fileA: file})
			f.do(write(fileA, slot+100, someBytes(1, 500)), write(fileA, 2*slot, someBytes(2, slot)))
			var p *point
			if event != "a seal" {
				p = f.seal()
			}
			f.do(write(fileA, 2*slot+50, someBytes(3, 100)), write(fileA, 3*slot+7, someBytes(4, 9)))
			f.do(resize(fileA, 5*slot+200), resize(fileA, 8*slot+30))

			view, object, moment := f.sets.ViewFile(fileA, 0, end), f.sets.ViewObject(fileA), f.models[fileA].clone()
			f.wantPlain("ViewFile", view.ObjectView)
			if object != view.ObjectView {
				f.fatal("ViewObject gives %+v, want the same as ViewFile, %+v (ADR 0068 §13)", object, view.ObjectView)
			}
			check := func(when string) {
				t.Helper()
				if err := f.compare(view, fileA, moment, 0, end); err != nil {
					f.fatal("a view from before %s, %s: %v", event, when, err)
				}
			}
			check("before it")
			over := func(from uint64) {
				f.do(write(fileA, 0, someBytes(from, 8*slot+30)))
			}
			switch event {
			case "a write":
				over(5)
			case "a seal":
				p = f.seal()
			case "an End":
				p.end()
			case "a GiveBack":
				p.make()
				p.giveBack()
			}
			check("after it")

			over(6)
			check("after a write to each chunk")
			f.do(resize(fileA, slot+1), resize(fileA, 9*slot))
			check("after a cut and growth")
			if f.running != nil {
				f.running.end()
				check("after the end of the point")
			}
			f.letGoAll()
			over(7)
			f.settle()
			check("after two points and the letting go")
		})
	}
}

// TestViewLimits covers ADR 0068 §13: Parts lie inside the range and end at the size, and a
// view of a file without a change has none.
func TestViewLimits(t *testing.T) {
	f := newFilesystem(t, slot, map[inode.Number]*builtFile{fileA: build(t, fullModel(slot, 6*slot+100)), fileB: build(t, fullModel(slot, 50))})
	untouched := func(what string, n inode.Number) {
		t.Helper()
		v := f.sets.ViewFile(n, 0, 20*slot)
		f.wantPlain(what, v.ObjectView)
		if v.HasSize || v.Keep != math.MaxUint64 || len(v.Parts) != 0 || v.Added != 0 {
			f.fatal("%s: the view has HasSize %v, Keep %d, %d Parts and Added %d, want false, 2^64 - 1, none and 0 (ADR 0068 §13)", what, v.HasSize,
				v.Keep, len(v.Parts), v.Added)
		}
	}
	untouched("two empty sets", fileA)

	added := func(what string, want uint64) {
		t.Helper()
		v := f.sets.ViewObject(fileA)
		f.wantPlain(what, v)
		if !v.HasSize || v.Size != f.models[fileA].size || v.Added != want {
			f.fatal("%s: the view has HasSize %v, Size %d and Added %d, want true, %d and %d (ADR 0068 §13)", what, v.HasSize, v.Size, v.Added,
				f.models[fileA].size, want)
		}
	}
	f.do(write(fileA, slot, someBytes(1, slot)))
	added("one chunk in the live set", slot)
	untouched("a change of another file", fileB)
	p := f.seal()
	added("one chunk in the sealed set", slot)
	f.do(write(fileA, slot+100, someBytes(2, 10)))
	added("one chunk in both sets", 2*slot)
	f.do(write(fileA, 4*slot+10, someBytes(3, 20)))
	f.do(write(fileA, 8*slot, someBytes(4, 100)))
	untouched("a change of another file in both sets", fileB)

	rng := rand.New(rand.NewPCG(historySeed, 1<<32))
	m := f.models[fileA]
	for range 400 {
		off := rng.Uint64N(10 * slot)
		end := off + rng.Uint64N(4*slot)
		v := f.sets.ViewFile(fileA, off, end)
		at := off
		for _, part := range v.Parts {
			stop := part.Off + uint64(len(part.P))
			if part.Off < at || stop > min(end, m.size) {
				f.fatal("seed %d: a view from %d to %d of a file of %d bytes has a Part from %d to %d after byte %d, want Parts that ascend inside "+
					"the range and end at the size (ADR 0068 §13)", historySeed, off, end, m.size, part.Off, stop, at)
			}
			at = stop
		}
		f.must(f.compare(v, fileA, m, off, end))
	}
	p.end()
	f.settle()
	untouched("after the points", fileA)
}

// TestKeepAtTheBeginningOfASet covers ADR 0068 §1: the size of the file at the beginning of a
// set counts for its Keep. So Keep is not above the size in the root below the next point.
func TestKeepAtTheBeginningOfASet(t *testing.T) {
	const size = 2*slot + 1000
	file := build(t, fullModel(slot, size))
	for _, tc := range []struct {
		name   string
		sealed op
		live   op
		keep   uint64
	}{
		{"the sealed set cuts the file", resize(fileA, 5000), write(fileA, 20_000, someBytes(1, 10)), 5000},
		{"the sealed set cuts it, and the live one lets it grow by a Resize", resize(fileA, 5000), resize(fileA, 30_000), 5000},
		{"the sealed set lets it grow", write(fileA, 30_000, someBytes(1, 10)), write(fileA, 50_000, someBytes(2, 10)), 30_010},
		{"the sealed set has its data alone", write(fileA, 10, someBytes(1, 10)), write(fileA, 20_000, someBytes(2, 10)), size},
		{"the sealed set has another file", write(fileB, 10, someBytes(1, 10)), write(fileA, 20_000, someBytes(2, 10)), size},
		{"the live set cuts it too", resize(fileA, 5000), resize(fileA, 4500), 4500},
		{"the live set has no change of the size", resize(fileA, 5000), write(fileA, 10, someBytes(2, 10)), 5000},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFilesystem(t, slot, map[inode.Number]*builtFile{fileA: file, fileB: file})
			f.do(tc.sealed)
			p := f.seal()
			f.do(tc.live)
			p.end()

			// The harness checks that Keep is not above the size in Sealed.Root.
			next := f.point()
			i := slices.IndexFunc(next.files, func(s splicedFile) bool { return s.number == fileA })
			if i < 0 {
				f.fatal("Files of the second point does not have the file (ADR 0068 §13)")
			}
			if got := next.files[i].edit.Keep; got != tc.keep {
				f.fatal("Keep of the second point is %d, and the file has %d bytes in Sealed.Root, want %d (ADR 0068 §1)", got,
					next.files[i].old.Size, tc.keep)
			}
			f.settle()
		})
	}
}

// TestSeveralInOneStep covers ADR 0068 §13: a step sees its own changes, also in one chunk and
// in several files.
func TestSeveralInOneStep(t *testing.T) {
	file := build(t, fullModel(slot, 3*slot+500))
	empty := build(t, fullModel(slot, 0))
	for _, tc := range []struct {
		name string
		ops  []op
	}{
		{"two writes to one chunk", []op{write(fileA, slot+10, someBytes(1, 100)), write(fileA, slot+50, someBytes(2, 200))}},
		{"a write, a cut of it, and growth", []op{write(fileA, slot, someBytes(1, slot)), resize(fileA, slot+100), resize(fileA, 3*slot)}},
		{"a write past the end, a cut of it, and another", []op{write(fileA, 6*slot, someBytes(1, 3000)), resize(fileA, 6*slot+10),
			write(fileA, 6*slot+200, someBytes(2, 10))}},
		{"a cut to 0, and a write", []op{resize(fileA, 0), write(fileA, slot+10, someBytes(1, 10))}},
		{"two files", []op{write(fileA, 10, someBytes(1, 100)), write(fileC, 2*slot-5, someBytes(2, 10))}},
		{"two files, one of them twice", []op{resize(fileA, 700), write(fileC, 0, make([]byte, slot)), write(fileA, 900, someBytes(1, 10))}},
		{"a whole chunk, and zeros over it", []op{write(fileA, slot, someBytes(1, slot)), write(fileA, slot, make([]byte, slot))}},
		// The step ends at the size at which it began, and is a change all the same.
		{"growth and back", []op{write(fileA, 5*slot, someBytes(1, 100)), resize(fileA, 3*slot+500)}},
		{"growth from 0 bytes and back", []op{write(fileB, slot, someBytes(1, 3*slot)), resize(fileB, 0)}},
	} {
		// The chunk is in the stored root, in the sealed set or in the live one.
		for _, from := range []boundary{storedPoint, sealOnly, nothing} {
			t.Run(fmt.Sprintf("%s, after %v", tc.name, from), func(t *testing.T) {
				f := newFilesystem(t, slot, map[inode.Number]*builtFile{fileA: file, fileB: empty, fileC: file})
				f.do(write(fileA, 20, someBytes(7, 2*slot)), write(fileC, slot, someBytes(8, 600)))
				f.cross(from)

				// The same step first fails after its writes: in a look, and then in its Apply.
				own := errors.New("the step's own error")
				failing := true
				c := f.call(tc.ops...)
				inner := c.step
				c.step = func(s *change.Step) error {
					if err := inner(s); err != nil {
						return err
					}
					if failing {
						return own
					}
					return nil
				}
				f.still("a step that fails after its writes", func() {
					if _, err := c.run(); err != own {
						f.fatal("the step returns its own error, and the call ends with %v, want that error unchanged (ADR 0068 §13)", err)
					}
				})
				failing = false
				f.must(c.prepare())
				failing = true
				f.still("a step that fails in its Apply", func() {
					if _, err := c.apply(); err != own {
						f.fatal("the step returns its own error in Apply, and Apply gives %v, want that error unchanged (ADR 0068 §13)", err)
					}
				})
				failing = false
				f.note("a step: %v", c.ops)
				f.finish(c)
				f.settle()
			})
		}
	}
}

// stampLength is the length of each of the two places that a writer of TestAllAtOnce writes.
const stampLength = 512

// stamp is a version, as often as it fits.
func stamp(version uint64) []byte {
	p := make([]byte, 0, stampLength)
	for len(p) < stampLength {
		p = binary.BigEndian.AppendUint64(p, version)
	}
	return p
}

// pair is the two places of a writer. Each step writes one version into both.
type pair struct {
	n    inode.Number
	a, b uint64

	// base is not 0 if the steps also move the end of the file, to base or behind it.
	base uint64
}

// version reads both places in one view. They must have one version everywhere, since a view
// has a step whole or not at all.
func (w pair) version(f *filesystem, sets *change.Sets) (uint64, error) {
	end := w.b + stampLength
	p, _, err := f.readView(sets.ViewFile(w.n, w.a, end), w.n, w.a, end)
	if err != nil {
		return 0, err
	}
	if uint64(len(p)) != end-w.a {
		return 0, fmt.Errorf("a view of %d from %d to %d has %d bytes (ADR 0068 §1)", w.n, w.a, end, len(p))
	}
	first := binary.BigEndian.Uint64(p)
	for _, place := range [][]byte{p[:stampLength], p[w.b-w.a:]} {
		for i := 0; i < stampLength; i += 8 {
			if v := binary.BigEndian.Uint64(place[i:]); v != first {
				return 0, fmt.Errorf("one view of %d has the versions %d and %d of a step that writes both places at %d and %d (ADR 0068 §1)", w.n,
					first, v, w.a, w.b)
			}
		}
	}
	return first, nil
}

// ops is the step that writes this version.
func (w pair) ops(version uint64) []op {
	ops := []op{write(w.n, w.a, stamp(version)), write(w.n, w.b, stamp(version))}
	if w.base > 0 {
		ops = append(ops, resize(w.n, w.base+version%3*1500))
	}
	return ops
}

// TestAllAtOnce covers ADR 0068 §2 and §3 under the race detector: writers, readers, points
// that fail and that are stored, each made by 8 goroutines at once, and LetGo. The writers go on
// until one point was given back beside them, and a later one stored.
func TestAllAtOnce(t *testing.T) {
	versions := uint64(150)
	if testing.Short() {
		versions = 40
	}

	// With so many versions the writers end in any case, also if no point does.
	limit := 50 * versions
	f := newFilesystem(t, slot, map[inode.Number]*builtFile{
		fileA: build(t, fullModel(slot, 20*slot+100)),
		fileB: build(t, fullModel(slot, 12*slot)),
		fileC: build(t, fullModel(slot, 8*slot)),
		fileD: build(t, twoNodes()),
	})
	pairs := []pair{
		{n: fileA, a: slot + 100, b: 2*slot + 5, base: 20*slot + 100},
		{n: fileA, a: 5 * slot, b: 7*slot - 200},
		{n: fileB, a: 0, b: slot - 256},
		{n: fileC, a: slot + 1, b: 3 * slot, base: 5*slot + 9},
		{n: fileD, a: 1630*slot + 9, b: 1645*slot + 9},
	}
	for _, w := range pairs {
		f.do(w.ops(1)...)
	}

	acked := make([]atomic.Uint64, len(pairs))
	wrong := make(chan error, 1)
	var failed atomic.Bool // somebody reported an error
	var enough atomic.Bool // a point was given back, and a later one stored
	report := func(err error) {
		failed.Store(true)
		select {
		case wrong <- err:
		default:
		}
	}
	done := make(chan struct{})
	running := func() bool {
		select {
		case <-done:
			return false
		default:
			return true
		}
	}

	var writers, others sync.WaitGroup
	for i, w := range pairs {
		acked[i].Store(1)
		writers.Add(1)
		go func() {
			defer writers.Done()
			for v := uint64(2); v <= limit && !failed.Load() && (v <= versions || !enough.Load()); v++ {
				c := f.newCall(nil)
				c.ops = w.ops(v)
				c.step = stepOf(c.ops...)
				if _, err := c.run(); err != nil {
					report(fmt.Errorf("writer %d, version %d: %w", i, v, err))
					return
				}
				c.clobber()
				acked[i].Store(v)
			}
		}()
	}
	for reader := range 3 {
		others.Add(1)
		go func() {
			defer others.Done()
			for i := reader; running(); i++ {
				k := i % len(pairs)
				low := acked[k].Load()
				v, err := pairs[k].version(f, f.sets)
				if err != nil {
					report(err)
					return
				}

				// The Apply of one more version can be done before acked has it.
				high := acked[k].Load() + 1
				if v < low || v > high {
					report(fmt.Errorf("a view shows version %d of writer %d, want one from %d to %d, by the Apply calls that had ended before and "+
						"after it (ADR 0068 §1)", v, k, low, high))
					return
				}
			}
		}()
	}
	others.Add(2)
	go func() {
		defer others.Done()
		for running() {
			f.sets.LetGo()
			time.Sleep(20 * time.Microsecond)
		}
	}()
	stored, back := 0, 0
	go func() {
		defer others.Done()
		for running() {
			z := f.sets.Seal()
			if z == nil {
				runtime.Gosched()
				continue
			}
			p, err := f.pointByMany(z)
			if err != nil {
				report(err)
				return
			}

			// The second point is given back, and then every third one.
			if (stored+back)%3 == 1 {
				f.sets.GiveBack(z)
				back++
				continue
			}
			if err := p.commit(); err != nil {
				report(err)
				return
			}
			stored++
			if back > 0 {
				enough.Store(true)
			}
		}
	}()
	writers.Wait()
	close(done)
	others.Wait()
	select {
	case err := <-wrong:
		t.Fatalf("%v", err)
	default:
	}
	t.Logf("%d points were stored and %d given back", stored, back)
	if stored == 0 || back == 0 || !enough.Load() {
		t.Errorf("beside at most %d versions of each writer, %d points were stored and %d given back, want one given back and a later one stored, "+
			"or the test shows too little (ADR 0068 §14)", limit, stored, back)
	}

	// The points of what is left. After each of them the sealed set is gone, so two are enough.
	var root inode.FileRecord
	for range 2 {
		if z := f.sets.Seal(); z != nil {
			p, err := f.pointByMany(z)
			if err == nil {
				err = p.commit()
			}
			if err != nil {
				t.Fatalf("a point after all steps: %v", err)
			}
		}
		root = f.sets.ViewObject(fileA).Root
	}
	if err := drain(f.sets); err != nil {
		t.Fatalf("%v", err)
	}
	for i, w := range pairs {
		last := acked[i].Load()
		for what, sets := range map[string]*change.Sets{"the Sets": f.sets, "new Sets on the stored root": f.newSets(root, 1000, nil)} {
			if v, err := w.version(f, sets); err != nil || v != last {
				t.Errorf("after all steps, %s show version %d of writer %d, with the error %v, want %d and nil (ADR 0068 §1)", what, v, i, err, last)
			}
		}
	}
	if live, sealed := f.charge(); live != 0 || sealed != 0 {
		t.Errorf("after all points and the letting go, the sets are charged %d and %d, want 0 and 0 (ADR 0068 §8)", live, sealed)
	}
	if err := f.store.intact(); err != nil {
		t.Error(err)
	}
}

// pointByMany makes the trees of one sealed set 8 times at once. All must give the same root. It
// returns one of the points. Raw.
func (f *filesystem) pointByMany(z *change.Sealed) (*point, error) {
	var points [8]*point
	var errs [8]error
	var all sync.WaitGroup
	for i := range points {
		points[i] = f.pointOf(z)
		all.Add(1)
		go func() {
			defer all.Done()
			errs[i] = points[i].build()
		}()
	}
	all.Wait()
	for i, p := range points {
		if errs[i] != nil {
			return nil, errs[i]
		}
		if p.root != points[0].root {
			return nil, fmt.Errorf("two makings of one sealed set give the roots %+v and %+v, want one (ADR 0068 §13)", p.root, points[0].root)
		}
	}
	return points[0], nil
}
