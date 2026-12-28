package change_test

// Tests of the charge, the room and the memory of a step and of the sets, part P5a of ADR 0068:
// §3, §8 and, of §14, a part of test 13. The numbers of the charge are worked out by hand.

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"runtime"
	"slices"
	"sync"
	"testing"

	"strata/internal/block"
	"strata/internal/budget"
	"strata/internal/change"
	"strata/internal/inode"
	"strata/internal/seal"
	"strata/internal/tree"
)

// The charges of ADR 0068 §8, in bytes.
const (
	kib int64 = 1024

	// chunkCharge is that of a changed chunk with a buffer of 4 KiB.
	chunkCharge = 4*kib + kib

	// objectCharge is that of an object with a change.
	objectCharge = kib + 512

	// inodeCharge is that of a whole block of the inode file: an old one that is held, or one
	// with a changed record.
	inodeCharge = 64*kib + kib
)

// nodeCharge is that of a node of level 0 with this number of entries: an old one that is held,
// or one that the point can make.
func nodeCharge(entries int64) int64 {
	return 16 + 40*entries + kib
}

// upperCharge is nodeCharge for a node above level 0.
func upperCharge(entries int64) int64 {
	return 16 + 50*entries + kib
}

// costs does one step that takes nothing out of the live set. Its Charge, and what Spend adds to
// the live charge, must both be want.
func (f *filesystem) costs(want int64, ops ...op) {
	f.t.Helper()
	f.note("a step: %v", ops)
	c := f.call(ops...)
	f.finish(c)
	if got := c.need.Charge(); got != want || c.after-c.before != want {
		f.fatal("the step %v has a Charge of %d, and the live charge rises by %d, want %d for both (ADR 0068 §8)", ops, got, c.after-c.before, want)
	}
}

// wantCharges checks what Charged or Spend reported last.
func (f *filesystem) wantCharges(when string, live, sealed int64) {
	f.t.Helper()
	if l, s := f.charge(); l != live || s != sealed {
		f.fatal("%s, the sets are charged %d and %d, want %d and %d (ADR 0068 §8)", when, l, s, live, sealed)
	}
}

// TestChargeByHand covers the first table of ADR 0068 §8. Files with a number below 256 are in
// one block of the inode file, which then has no node.
func TestChargeByHand(t *testing.T) {
	oneChunk := build(t, fullModel(slot, slot))
	oneKiB := build(t, fullModel(slot, 1024))
	fourSlots := build(t, fullModel(slot, 4*slot))

	// The first change of a file of one chunk: the block of its record is held and is made anew.
	const first = objectCharge + 2*inodeCharge

	t.Run("a write of 1 KiB to a chunk of 4 KiB, and then 1 byte", func(t *testing.T) {
		f := newFilesystem(t, slot, map[inode.Number]*builtFile{fileA: oneChunk})
		f.costs(chunkCharge+first, write(fileA, 100, someBytes(1, 1024)))
		f.costs(0, write(fileA, 3000, someBytes(2, 1)))
		f.settle()
	})
	t.Run("a write over a file of 1 KiB, and growth in place", func(t *testing.T) {
		f := newFilesystem(t, slot, map[inode.Number]*builtFile{fileA: oneKiB})
		f.costs(2*kib+first, write(fileA, 0, someBytes(1, 1024)))
		f.costs(kib, write(fileA, 1024, someBytes(2, 1000)))
		f.costs(2*kib, resize(fileA, 2049))
		f.settle()
	})
	t.Run("a write to a sealed chunk", func(t *testing.T) {
		f := newFilesystem(t, slot, map[inode.Number]*builtFile{fileA: oneChunk})
		f.do(write(fileA, 100, someBytes(1, 1024)))
		p := f.seal()
		f.wantCharges("after the seal", 0, chunkCharge+first)

		// The sealed set holds the old block, so only that one is charged for it.
		f.costs(chunkCharge+objectCharge+inodeCharge, write(fileA, 3000, someBytes(2, 1)))
		f.wantCharges("after a write to the sealed chunk", chunkCharge+objectCharge+inodeCharge, chunkCharge+first)
		p.giveBack()
		f.wantCharges("after the giving back", chunkCharge+first, 0)
		f.settle()
	})
	t.Run("a cut of a sealed chunk", func(t *testing.T) {
		f := newFilesystem(t, slot, map[inode.Number]*builtFile{fileA: oneChunk})
		f.do(write(fileA, 0, someBytes(1, slot)))
		f.seal()
		f.costs(chunkCharge+objectCharge+inodeCharge, resize(fileA, 1500))
		f.wantCharges("after a cut of the sealed chunk", chunkCharge+objectCharge+inodeCharge, chunkCharge+first)
		f.settle()
	})
	t.Run("a file with a node", func(t *testing.T) {
		f := newFilesystem(t, slot, map[inode.Number]*builtFile{fileA: fourSlots})

		// The old node is held, and the point makes a new one.
		f.costs(chunkCharge+first+2*nodeCharge(4), write(fileA, slot, someBytes(1, slot)))
		f.costs(chunkCharge, write(fileA, 3*slot, someBytes(2, slot)))
		f.settle()
	})
	t.Run("two files in one block of the inode file", func(t *testing.T) {
		f := newFilesystem(t, slot, map[inode.Number]*builtFile{fileA: oneChunk, fileB: oneChunk})
		f.costs(chunkCharge+first, write(fileA, 0, someBytes(1, slot)))
		f.costs(chunkCharge+objectCharge, write(fileB, 0, someBytes(2, slot)))
		f.settle()
	})
	t.Run("two files in two blocks of the inode file", func(t *testing.T) {
		f := newFilesystem(t, slot, map[inode.Number]*builtFile{fileA: oneChunk, fileC: oneChunk})
		f.costs(chunkCharge+first+2*nodeCharge(2), write(fileA, 0, someBytes(1, slot)))
		f.costs(chunkCharge+first, write(fileC, 0, someBytes(2, slot)))
		f.settle()
	})
	t.Run("the places of a file that both sets change", func(t *testing.T) {
		f := newFilesystem(t, slot, map[inode.Number]*builtFile{fileA: build(t, fullModel(slot, 2*slot))})
		f.do(resize(fileA, slot), write(fileA, 4999*slot, someBytes(1, slot)))
		p := f.seal()

		// Slots 0 and 4,999 are under two nodes of level 0. The node above has at most 4 entries.
		nodes := 2*nodeCharge(int64(nodeSlots)) + upperCharge(4)
		if nodes != 134_360 {
			f.fatal("the nodes are %d bytes by the formula of the test, want 134,360 (ADR 0068 §8)", nodes)
		}
		sealed := chunkCharge + first + nodeCharge(2) + nodes
		f.wantCharges("after the seal", 0, sealed)
		f.costs(chunkCharge+objectCharge+inodeCharge+nodeCharge(int64(nodeSlots))+upperCharge(4), write(fileA, 0, someBytes(2, slot)))

		// Growth: the last slot before the Keep of the live set is 4,999.
		f.costs(nodeCharge(int64(nodeSlots)), resize(fileA, 6000*slot))
		f.wantCharges("after the growth", chunkCharge+objectCharge+inodeCharge+nodes, sealed)
		p.giveBack()
		f.wantCharges("after the giving back", 2*chunkCharge+first+nodeCharge(2)+nodes, 0)
		f.quiet = true
		f.point()
		f.letGoAll()
		f.wantCharges("after the point and the letting go", 0, 0)
	})
	t.Run("a place that only the sealed set has, and a giving back", func(t *testing.T) {
		f := newFilesystem(t, slot, map[inode.Number]*builtFile{fileA: build(t, fullModel(slot, 5000*slot))})

		// The old top node has 4 entries, and the last node of level 0 has 5,000 - 3 * 1,638 = 86.
		full, top := nodeCharge(int64(nodeSlots)), upperCharge(4)
		sealed := chunkCharge + first + top + nodeCharge(86) + full + top
		f.costs(sealed, write(fileA, 4999*slot, someBytes(1, slot)))
		p := f.seal()

		// The sealed set holds the old top node. The old first node is full.
		live := chunkCharge + objectCharge + inodeCharge + full + full + top
		f.costs(live, write(fileA, 0, someBytes(2, slot)))
		f.wantCharges("after a write under another node", live, sealed)
		p.giveBack()

		// The nodes that the point can make are those of slots 0 and 4,999.
		nodes := 2*full + top
		f.wantCharges("after the giving back", 2*chunkCharge+first+top+nodeCharge(86)+full+nodes, 0)
		f.settle()
	})
	t.Run("a write over a whole chunk whose buffer was sealed, after a giving back", func(t *testing.T) {
		f := newFilesystem(t, slot, map[inode.Number]*builtFile{fileA: oneChunk})
		f.do(write(fileA, 0, someBytes(1, slot)))
		f.seal().giveBack()
		f.wantCharges("after the giving back", chunkCharge+first, 0)
		c := f.call(write(fileA, 0, someBytes(2, slot)))
		f.finish(c)
		if got := c.need.Charge(); got != chunkCharge {
			f.fatal("Charge = %d for a write over a chunk whose buffer was sealed, want %d, the whole new chunk (ADR 0068 §3, §8)", got, chunkCharge)
		}
		f.wantCharges("after the write, which takes the old chunk out", chunkCharge+first, 0)
		f.settle()
	})
	t.Run("a write to a part of a hole", func(t *testing.T) {
		// Slots 1 and 3 are holes, and slot 3 has 500 bytes. The node has 4 entries.
		holes := build(t, newModel(slot, 3*slot+500, run{0, 1}, run{2, 3}))
		f := newFilesystem(t, slot, map[inode.Number]*builtFile{fileA: holes})
		f.costs(2*kib+first+2*nodeCharge(4), write(fileA, 3*slot+100, someBytes(1, 200)))
		f.costs(chunkCharge, write(fileA, slot+100, someBytes(2, 200)))
		f.settle()
	})
	t.Run("growth and back in one step", func(t *testing.T) {
		for _, tc := range []struct {
			files map[inode.Number]*builtFile
			nodes int64 // the new nodes of the inode file
		}{
			{map[inode.Number]*builtFile{fileA: fourSlots}, 0},
			{map[inode.Number]*builtFile{fileA: fourSlots, fileC: oneChunk}, nodeCharge(2)},
		} {
			f := newFilesystem(t, slot, tc.files)
			f.do(write(fileA, 3*slot, someBytes(1, slot)))
			f.seal()
			f.costs(objectCharge+inodeCharge+tc.nodes, write(fileA, 5*slot, someBytes(2, 100)), resize(fileA, 4*slot))
			f.settle()
		}
	})
}

// eachLook looks with much room until nothing is missing. After each look that misses something,
// and before the fetch, it calls check.
func (f *filesystem) eachLook(c *call, check func()) {
	f.t.Helper()
	c.room = muchRoom
	for {
		err := c.look()
		if err == nil {
			return
		}
		if !errors.Is(err, change.ErrAgain) {
			f.fatal("Look with a room of 5 MiB = %v, want nil or ErrAgain (ADR 0068 §3)", err)
		}
		check()
		f.must(c.fetch())
	}
}

// TestChargeOfAnUnfinishedStep covers ADR 0068 §3 and §8: if a step lacked a block, or a look met
// an error in one, Charge has only the old blocks that were asked for. The records of fileA and
// fileC are in two blocks of the inode file, so that has a node with 2 entries.
func TestChargeOfAnUnfinishedStep(t *testing.T) {
	// The node of the inode file and the block with the record of fileA, both fetched.
	const record = 16 + 40*2 + kib + inodeCharge

	t.Run("an old chunk to fetch counts as the largest one", func(t *testing.T) {
		// The files have other sizes, so that their nodes are two blocks. The last chunk of fileA has
		// 500 bytes. The files are judged by ascending number, so fileA comes first.
		large := build(t, fullModel(slot, 4*slot))
		f := newFilesystem(t, slot, map[inode.Number]*builtFile{fileA: build(t, fullModel(slot, 3*slot+500)), fileC: large})
		old := refOf(seal.KindData, content(slot, 3)[:500])
		broken := block.Ref{Kind: seal.KindIndirect, Name: large.root.Name}
		sound, err := f.store.Fetch(context.Background(), broken)
		f.must(err)
		ops := []op{write(fileA, 3*slot+100, someBytes(1, 200)), write(fileC, slot+100, someBytes(2, 200))}

		// The reads of still need the node, so it is whole again at the end of try.
		f.still("a step on a file whose node has a wrong magic", func() {
			other := bytes.Clone(sound)
			other[0] ^= 0xff
			f.store.replace(broken, other)
			c := f.call(ops...)
			c.room = muchRoom

			// shown says whether the last look lacked the old chunk of fileA and had both nodes.
			shown := false
			err := c.look()
			for ; errors.Is(err, change.ErrAgain); err = c.look() {
				refs := c.need.Refs()
				shown = slices.Contains(refs, old) && !slices.Contains(refs, broken)
				if shown {
					// Both blocks with a record, both nodes, and the chunk.
					want := record + inodeCharge + 2*nodeCharge(4) + chunkCharge
					if got := c.need.Charge(); got != want {
						f.fatal("Charge = %d for a look that does not judge all and asks for an old chunk of 500 bytes, want %d, with 4 KiB and 1 KiB "+
							"for that chunk (ADR 0068 §8)", got, want)
					}
				}
				f.must(c.fetch())
			}
			c.need.Drop()
			f.store.replace(broken, sound)
			f.wantMalformed("a wrong magic, when nothing is missing", err, broken)
			if !shown {
				f.fatal("the look before the error of the node does not ask for the old chunk of the other file, so the case shows nothing (ADR 0068 §3)")
			}
		})
		f.do(ops...)
		f.settle()
	})
	t.Run("the changes are not judged", func(t *testing.T) {
		file := build(t, fullModel(slot, 4*slot))
		f := newFilesystem(t, slot, map[inode.Number]*builtFile{fileA: file, fileC: build(t, fullModel(slot, 500))})
		cut := resize(fileA, 0)
		isCut := false
		c := f.newCall(func(s *change.Step) error {
			isCut = false
			if err := cut.do(s); err != nil {
				return err
			}
			isCut = true
			return lookUp(fileC)(s)
		})
		c.ops = []op{cut}
		shown := false
		f.eachLook(c, func() {
			refs := c.need.Refs()
			if slices.Contains(refs, block.Ref{Kind: seal.KindIndirect, Name: file.root.Name}) {
				f.fatal("a look of a Resize to 0 asks for the node of the file (ADR 0068 §3)")
			}
			if !isCut {
				return
			}
			shown = true
			if len(refs) != 1 || refs[0].Kind != seal.KindInodeFile {
				f.fatal("after the Resize to 0, Refs is %v, want only the block with the record of the other file (ADR 0068 §3)", refs)
			}
			if got, want := c.need.Charge(), record+inodeCharge; got != want {
				f.fatal("Charge = %d for a step that changed one file and lacks the record of another, want %d, the old blocks alone (ADR 0068 §8)",
					got, want)
			}
		})
		if !shown {
			f.fatal("no look lacks the second record after the Resize, so the case shows nothing (ADR 0068 §3)")
		}
		f.finish(c)
		f.settle()
	})
}

// asking is a tree.Blocks over a sealed set that notes the length of each block it was asked for.
type asking struct {
	z     *change.Sealed
	mu    sync.Mutex
	asked map[block.Ref]int64
}

func (a *asking) Name(k seal.Kind, plaintext []byte) (block.Ref, error) {
	return refOf(k, plaintext), nil
}

func (a *asking) Fetch(_ context.Context, r block.Ref) ([]byte, error) {
	p, ok := a.z.Held(r)
	if !ok {
		return nil, missing(r)
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.asked[r] = int64(len(p))
	return p, nil
}

// weight is a lower bound of the memory of a point that has its trees: the buffers of its
// chunks, each held block that it asks for, and each node and block of the inode file it makes.
func weight(p *point) (int64, error) {
	ctx := context.Background()
	a := &asking{z: p.z, asked: make(map[block.Ref]int64)}
	data, err := tree.New(a, p.f.layout)
	if err != nil {
		return 0, err
	}
	inodes, err := tree.New(a, tree.InodeFileLayout())
	if err != nil {
		return 0, err
	}
	file, err := inode.NewFile(a, p.f.codec)
	if err != nil {
		return 0, err
	}
	sum := int64(0)
	for _, s := range p.files {
		root, blocks, err := data.Splice(ctx, s.old, s.edit)
		if err == nil {
			err = data.Check(ctx, s.old, s.edit, root, blocks)
		}
		if err != nil {
			return 0, err
		}
		for _, c := range s.edit.Chunks {
			sum += int64(cap(c.Data))
		}
	}
	at := p.z.Root()
	for _, c := range p.inodeEdit.Chunks {
		if _, err := file.ReadBlock(ctx, at, c.Index); err != nil {
			return 0, err
		}
	}
	root, blocks, err := inodes.Splice(ctx, at.Tree, p.inodeEdit)
	if err == nil {
		err = inodes.Check(ctx, at.Tree, p.inodeEdit, root, blocks)
	}
	if err != nil {
		return 0, err
	}
	for _, n := range a.asked {
		sum += n
	}
	for _, b := range p.made {
		if b.Ref.Kind == seal.KindIndirect || b.Ref.Kind == seal.KindInodeFile {
			sum += int64(len(b.Plaintext))
		}
	}
	return sum, nil
}

// TestChargeIsNeverBelowTheBytes covers the rule of ADR 0068 §8 in random histories: the charge of
// a sealed set is at least the memory of its point.
func TestChargeIsNeverBelowTheBytes(t *testing.T) {
	t.Parallel()
	count := 24
	if testing.Short() {
		count = 6
	}
	large := []*builtFile{build(t, halves()), build(t, alternate()), build(t, twoNodes())}
	points := 0
	for id := range count {
		rng := rand.New(rand.NewPCG(historySeed, 1<<40+uint64(id)))
		fourth := build(t, fullModel(slot, 9*slot+77))
		if id%2 == 0 {
			fourth = large[id/2%len(large)]
		}
		f := newFilesystem(t, slot, startFiles(t, rng, fourth))
		f.name = fmt.Sprintf("seed %d, history 2^40 + %d", historySeed, id)
		h := &history{f: f, rng: rng, seen: new(seen)}
		var last *point
		for range 40 {
			h.act()
			p := f.running
			if p == nil || !p.built || p == last {
				continue
			}
			last = p
			points++
			bytes, err := weight(p)
			f.must(err)
			if _, sealed := f.charge(); sealed < bytes {
				f.fatal("the sealed set is charged %d, and its chunks, the held blocks of its point and the new ones have %d bytes, want no less "+
					"(ADR 0068 §8)", sealed, bytes)
			}
		}
		if h.waiting != nil {
			h.callInParts()
		}
		f.settle()
	}
	if points == 0 {
		t.Errorf("seed %d: no history had a point, so the test shows nothing (ADR 0068 §8)", historySeed)
	}
}

// looksWith does one Look with this room, and checks its result. A nil want stands for nil.
func (f *filesystem) looksWith(what string, c *call, size int64, want error) {
	f.t.Helper()
	c.room = size
	if err := c.look(); !errors.Is(err, want) {
		f.fatal("%s: Look with a room of %d = %v, want %v. Charge is %d (ADR 0068 §3, §8)", what, size, err, want, c.need.Charge())
	}
}

// appliesWith does one Apply with this room, and checks its error.
func (f *filesystem) appliesWith(what string, c *call, size int64, want error) {
	f.t.Helper()
	c.room = size
	if _, err := c.apply(); !errors.Is(err, want) {
		f.fatal("%s: Apply with a room of %d = %v, want %v. Charge is %d (ADR 0068 §3, §8)", what, size, err, want, c.need.Charge())
	}
}

// TestRoomComesFirst covers ADR 0068 §3 and §8: a call has the room of its Charge, and no byte
// less, before a look keeps anything and before a change.
func TestRoomComesFirst(t *testing.T) {
	file := build(t, fullModel(slot, 4*slot+500))
	for _, o := range []op{
		write(fileA, slot+100, someBytes(1, 200)),
		write(fileA, slot, someBytes(1, slot)),
		write(fileA, 2*slot, make([]byte, slot)),
		write(fileA, 7*slot+5, someBytes(1, 10)),
		resize(fileA, 2*slot+500),
		resize(fileA, 6*slot),
		resize(fileA, 0),
	} {
		for _, from := range []boundary{storedPoint, sealOnly} {
			t.Run(fmt.Sprintf("%v, after %v", o, from), func(t *testing.T) {
				f := newFilesystem(t, slot, map[inode.Number]*builtFile{fileA: file})
				f.do(write(fileA, slot+10, someBytes(2, 2*slot)))
				f.cross(from)
				if from == storedPoint {
					f.letGoAll()
				}
				c := f.call(o)
				f.note("the looks of %v", o)
				f.must(c.prepare())
				charge := c.need.Charge()
				if charge <= 0 {
					f.fatal("Charge = %d for a step that changes a file which the live set does not have, want more than 0 (ADR 0068 §8)", charge)
				}
				f.looksWith("one byte too little", c, charge-1, change.ErrRoom)
				f.looksWith("exactly Charge", c, charge, nil)
				f.still("an Apply without room", func() {
					f.appliesWith("one byte too little", c, charge-1, change.ErrRoom)
				})
				before := c.need.Charge()
				c.need.Drop()
				if after := c.need.Charge(); after != before || len(c.need.Refs()) != 0 {
					f.fatal("after Drop, Charge is %d and Refs has %d blocks, want %d and none (ADR 0068 §13)", after, len(c.need.Refs()), before)
				}
				f.finish(c)
				if c.need.Charge() <= 0 {
					f.fatal("Charge = %d after an Apply that changed something, want its need (ADR 0068 §13)", c.need.Charge())
				}
				f.settle()
			})
		}
	}
}

// TestStepsThatChangeNothing covers ADR 0068 §13: which steps are a change. The harness checks the
// number of the set and the calls of Spend.
func TestStepsThatChangeNothing(t *testing.T) {
	const size = 4*slot + 500
	f := newFilesystem(t, slot, map[inode.Number]*builtFile{fileA: build(t, fullModel(slot, size)), fileB: build(t, fullModel(slot, 0))})
	nothings := func() {
		t.Helper()
		f.do(write(fileA, 10, nil))
		f.do(write(fileA, 100*slot, nil))
		f.do(resize(fileA, size))
		f.do(resize(fileB, 0), write(fileB, 0, nil), resize(fileA, size))
		f.do()
	}
	nothings()
	f.do(write(fileA, 5*slot, someBytes(1, 100)), resize(fileA, size))
	nothings()
	p := f.seal()
	nothings()
	f.do(write(fileA, 5*slot, someBytes(1, 100)), resize(fileA, size))
	nothings()
	p.end()
	f.settle()
	nothings()
}

// TestAnswerWithoutRoom covers ADR 0068 §3: if the sets hold every block of the look-up, a Look
// without room gives the error of step at once.
func TestAnswerWithoutRoom(t *testing.T) {
	f := newFilesystem(t, slot, map[inode.Number]*builtFile{fileA: build(t, fullModel(slot, 4*slot))})
	own := errors.New("the step's own error")
	f.do(write(fileA, slot, someBytes(1, slot)))
	for _, from := range []boundary{nothing, sealOnly} {
		f.cross(from)
		for name, ops := range map[string][]op{
			"a look-up alone":           nil,
			"a write of a whole chunk":  {write(fileA, 2*slot, someBytes(2, slot))},
			"a write into a held chunk": {write(fileA, slot+5, someBytes(2, 10))},
		} {
			c := f.newCall(func(s *change.Step) error {
				if _, ok, err := s.Object(fileA); err != nil || !ok {
					return fmt.Errorf("Object = %v, %w", ok, err)
				}
				if err := stepOf(ops...)(s); err != nil {
					return err
				}
				return own
			})
			f.still(name, func() {
				if err := c.look(); err != own || c.fetches != 0 {
					f.fatal("%s, after %v: Look without room = %v, want the error of step at the first look (ADR 0068 §3)", name, from, err)
				}
			})
			c.need.Drop()
		}
	}
	f.settle()
}

// TestLargestCallsFit covers the chunks of the largest calls of ADR 0068 §8: they fit in the least
// B, and a room of internal/budget is enough for them. The files have small trees, so the full
// nodes that §8 counts are not in it. TestChargeByHand and the internal tests cover the charge of
// nodes, and the largest calls with full nodes come with P5b.
func TestLargestCallsFit(t *testing.T) {
	const length = 1 << 20
	for _, chunk := range []uint64{4 << 10, 700 << 10, 1 << 20, 16 << 20} {
		limit := budget.LeastLimit(uint32(chunk))

		// The last chunk of short becomes longer. In data, the 1 MiB lies over a border.
		short, data := newModel(chunk, 0), newModel(chunk, 0)
		short.write(2*chunk, someBytes(1, chunk-500))
		data.write(0, someBytes(2, (length/chunk+3)*chunk))
		files := map[inode.Number]*builtFile{fileA: build(t, short), fileB: build(t, data)}
		for _, o := range []op{
			write(fileA, 5*chunk-1000, someBytes(3, length)),
			write(fileB, chunk-1000, make([]byte, length)),
			write(fileB, chunk-1000, someBytes(3, length)),
			resize(fileB, chunk+500),
		} {
			t.Run(fmt.Sprintf("chunks of %d bytes, %v", chunk, o), func(t *testing.T) {
				b, err := budget.New(budget.Config{MaxDirty: 2 * limit, MaxChunk: uint32(chunk)})
				if err != nil {
					t.Fatalf("budget.New = %v, want nil (ADR 0068 §13)", err)
				}
				f := newFilesystem(t, chunk, files)
				f.sets = f.newSets(f.root, firstCounter, b.Set)
				c := f.call(o)
				c.room = limit
				f.must(c.prepare())
				if c.room != limit {
					f.fatal("the step needs %d bytes at one of its looks, want at most the least B, which is %d (ADR 0068 §8)", c.room, limit)
				}
				taken, err := b.Take(context.Background(), limit, false)
				if err != nil {
					f.fatal("Take of the least B = %v, want nil (ADR 0068 §8)", err)
				}
				set, err := f.sets.Apply(c.need, taken, c.step)
				if err == nil {
					err = c.wrong
				}
				if err != nil || set != 1 || taken.Size() != 0 {
					f.fatal("Apply with a room of internal/budget = %d, %v, and leaves a room of %d, want 1, nil and 0 (ADR 0068 §13)", set, err,
						taken.Size())
				}
				m := f.models[o.n]
				o.apply(m)
				for _, at := range []uint64{o.off, o.off + uint64(len(o.p)), m.size, 3 * chunk} {
					off, end := at-min(at, 1000), at+1000
					f.must(f.compare(f.sets.ViewFile(o.n, off, end), o.n, m, off, end))
				}
			})
		}
	}
}

// TestSmallNeighbours covers ADR 0068 §8: a block of Refs counts with the length that its parent
// claims. The file has one full node, and then ten ranges, each twice as long as the one before,
// with one chunk each. With a few zeros in the full node, all could join.
func TestSmallNeighbours(t *testing.T) {
	const zeros = 30
	runs := []run{{0, nodeSlots}}
	for first := nodeSlots; first < 1024*nodeSlots; first *= 2 {
		runs = append(runs, run{first + first/2, first + first/2 + 1})
	}
	f := newFilesystem(t, slot, map[inode.Number]*builtFile{fileA: build(t, newModel(slot, 1024*nodeSlots*slot, runs...))})
	c := f.call(write(fileA, 10*slot, make([]byte, zeros*slot)))
	c.room = muchRoom

	// The step, the block of its record, its new nodes, the old top node with 11 entries, the full
	// node, and ten neighbours of a hole, a chunk and a hole.
	want := zeros*chunkCharge + objectCharge + 2*inodeCharge + nodeCharge(int64(nodeSlots)) + upperCharge(1024) + upperCharge(11) +
		nodeCharge(int64(nodeSlots)) + 10*nodeCharge(3)
	most := 0
	for {
		err := c.look()
		if err == nil {
			break
		}
		if !errors.Is(err, change.ErrAgain) {
			f.fatal("Look with a room of 5 MiB = %v, want nil or ErrAgain (ADR 0068 §3)", err)
		}
		nodes := 0
		for _, r := range c.need.Refs() {
			if r.Kind == seal.KindIndirect {
				nodes++
			}
		}
		most = max(most, nodes)
		if got := c.need.Charge(); nodes >= 8 && got > want+inodeCharge {
			f.fatal("Charge is %d with %d nodes in Refs, want about %d, since most of them claim 3 entries (ADR 0068 §8)", got, nodes, want)
		}
		f.must(c.fetch())
	}
	if most < 8 {
		f.fatal("no look names 8 nodes or more, but at most %d, so the case shows nothing (ADR 0068 §3)", most)
	}
	f.finish(c)
	f.point()
	f.letGoAll()
	f.wantCharges("after the point and the letting go", 0, 0)
}

// liveMemory is what is left in the heap after two collections. Only a test that does not run
// beside others can use it.
func liveMemory() int64 {
	runtime.GC()
	runtime.GC()
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	return int64(m.HeapAlloc)
}

// bareDo does a step without the models, so that nothing but the sets keeps the bytes.
func (f *filesystem) bareDo(ops ...op) {
	f.t.Helper()
	_, err := f.newCall(stepOf(ops...)).run()
	f.must(err)
}

// barePoint makes and stores the trees of a sealed set, without the models. Then it lets go of
// all blocks. The store forgets each block that is longer than 1 MiB.
func (f *filesystem) barePoint(z *change.Sealed) {
	f.t.Helper()
	p := f.pointOf(z)
	f.must(p.build())
	f.must(p.commit())
	f.must(drain(f.sets))
	for _, b := range p.made {
		if len(b.Plaintext) > 1<<20 {
			f.store.drop(b.Ref)
		}
	}
}

// TestBufferLargerThanItsChunk covers ADR 0068 §8 and §14, test 13: a sealed chunk of 1 KiB has a
// buffer of 32 MiB. A look counts all of that, and keeps the buffer only if it has the room.
func TestBufferLargerThanItsChunk(t *testing.T) {
	const chunk = 32 << 20
	for _, hasRoom := range []bool{false, true} {
		t.Run(fmt.Sprintf("with room: %v", hasRoom), func(t *testing.T) {
			f := newFilesystem(t, chunk, map[inode.Number]*builtFile{fileA: build(t, fullModel(chunk, 0))})
			f.bareDo(write(fileA, 0, someBytes(1, chunk)))
			z := f.sets.Seal()
			f.bareDo(resize(fileA, 1024))
			f.barePoint(z)
			z = f.sets.Seal()

			c := f.newCall(stepOf(write(fileA, 10, []byte{0x5a})))
			with := liveMemory()
			f.looksWith("a sealed chunk with a large buffer", c, 0, change.ErrRoom)
			charge := c.need.Charge()
			if charge < chunk {
				f.fatal("Charge = %d, want at least the capacity of the sealed buffer, which is %d (ADR 0068 §8)", charge, chunk)
			}
			if hasRoom {
				f.must(c.handle(change.ErrRoom))
				f.looksWith("the same with room", c, charge, nil)
			}
			f.barePoint(z)
			z = nil
			after := liveMemory()
			if !hasRoom && with-after < chunk/2 {
				f.fatal("the live memory was %d and is %d after the point, so a look without room keeps the sealed buffer (ADR 0068 §3, §8)", with, after)
			}
			if hasRoom && with-after > chunk/2 {
				f.fatal("the live memory was %d and is %d after the point, so the Need does not keep the sealed buffer that it copied (ADR 0068 §3)",
					with, after)
			}

			_, err := c.run()
			f.must(err)
			want := &model{slot: chunk, slots: make(map[uint64][]byte)}
			want.write(0, someBytes(1, 1024))
			want.write(10, []byte{0x5a})
			f.must(f.compare(f.sets.ViewFile(fileA, 0, 2000), fileA, want, 0, 2000))
			f.barePoint(f.sets.Seal())
			f.must(f.compare(f.sets.ViewFile(fileA, 0, 2000), fileA, want, 0, 2000))
			if left := liveMemory(); with-left < chunk/2 {
				f.fatal("the live memory was %d and is %d after Apply and a point, so the Need still has the buffer (ADR 0068 §13)", with, left)
			}
			runtime.KeepAlive(c)
		})
	}
}

// oneLargeChunk is a filesystem with a file of one chunk, of which only the store has the bytes.
func oneLargeChunk(t *testing.T, chunk uint64) *filesystem {
	t.Helper()
	m := newModel(chunk, 0)
	m.write(0, someBytes(1, chunk))
	f := newFilesystem(t, chunk, map[inode.Number]*builtFile{fileA: build(t, m)})
	f.models = nil
	return f
}

// TestNeedLetsGo covers ADR 0068 §3, §8 and §13: a Need lets go of an old chunk when it has a
// copy, and of everything at Drop and after an Apply that succeeded.
func TestNeedLetsGo(t *testing.T) {
	const chunk = 16 << 20
	f := oneLargeChunk(t, chunk)
	old := refOf(seal.KindData, someBytes(1, chunk))
	c := f.newCall(stepOf(write(fileA, 5, someBytes(2, 10))))
	c.room = 4 * chunk
	fetched := int64(0)
	for {
		err := c.look()
		if err == nil {
			break
		}
		if !errors.Is(err, change.ErrAgain) {
			f.fatal("Look = %v, want nil or ErrAgain (ADR 0068 §3)", err)
		}
		hasOld := slices.Contains(c.need.Refs(), old)
		f.must(c.fetch())
		if hasOld {
			f.store.drop(old)
			fetched = liveMemory()
		}
	}
	if fetched == 0 {
		f.fatal("no look names the old chunk of a write to a part of it (ADR 0068 §3)")
	}
	if copied := liveMemory(); copied-fetched > chunk/2 {
		f.fatal("the live memory was %d with the old chunk and is %d with its copy, so the Need has both (ADR 0068 §8)", fetched, copied)
	}
	c.need.Drop()
	dropped := liveMemory()
	if fetched-dropped < chunk/2 {
		f.fatal("the live memory was %d with the old chunk and is %d after Drop, so the Need still has a chunk (ADR 0068 §13)", fetched, dropped)
	}

	f.store.put(old, someBytes(1, chunk))
	_, err := c.run()
	f.must(err)
	f.store.drop(old)
	f.barePoint(f.sets.Seal())
	if applied := liveMemory(); applied-dropped > chunk/2 {
		f.fatal("the live memory was %d after Drop and is %d after an Apply and a point, so the Need or the sets still have a chunk (ADR 0068 §13)",
			dropped, applied)
	}
	runtime.KeepAlive(c)
}

// TestEndKeepsNoData covers ADR 0068 §3 and §13: End gives the live set the new nodes and blocks
// of the inode file, and no chunk of data.
func TestEndKeepsNoData(t *testing.T) {
	f := newFilesystem(t, slot, map[inode.Number]*builtFile{fileA: build(t, fullModel(slot, 4*slot)), fileB: build(t, fullModel(slot, slot))})
	f.do(write(fileA, slot, someBytes(1, 2*slot)))
	p := f.seal()
	f.do(write(fileB, 0, someBytes(2, slot)))
	p.end()
	next := f.seal()
	kinds := make(map[seal.Kind]int)
	for _, b := range p.made {
		kinds[b.Ref.Kind]++
		got, ok := next.z.Held(b.Ref)
		if isData := b.Ref.Kind == seal.KindData; ok == isData {
			f.fatal("Held of a new block of kind %v after End = %v, want %v (ADR 0068 §3)", b.Ref.Kind, ok, !isData)
		}
		if ok && !bytes.Equal(got, b.Plaintext) {
			f.fatal("Held gives other bytes than those of the new block %v (ADR 0068 §3)", b.Ref)
		}
	}
	if kinds[seal.KindData] != 2 || kinds[seal.KindIndirect] == 0 || kinds[seal.KindInodeFile] == 0 {
		f.fatal("the point made these numbers of blocks by kind: %v, want 2 chunks, a node and a block of the inode file (ADR 0068 §4)", kinds)
	}
	f.settle()
}

// TestEndOverAnUnfinishedList covers ADR 0068 §3, Letting go: if a point ends before LetGo gave
// false, the new list has every block that the live set then holds, and nothing is lost.
func TestEndOverAnUnfinishedList(t *testing.T) {
	f := newFilesystem(t, slot, map[inode.Number]*builtFile{
		fileA: build(t, fullModel(slot, 4*slot)),
		fileD: build(t, twoNodes()),
		fileE: build(t, fullModel(slot, 0)),
	})
	f.do(write(fileA, slot, someBytes(1, slot)))
	p := f.seal()
	f.do(write(fileE, 0, someBytes(2, 1100*slot)))
	p.end()
	if !f.letGo() {
		f.fatal("the first LetGo gives false, and the live set has more than 1,100 places, want true (ADR 0068 §3)")
	}
	p = f.seal()
	p.make()
	f.do(write(fileD, 1650*slot, someBytes(3, slot)))

	// This is end without the rest of LetGo.
	f.note("the point is stored, and the list is not finished")
	for _, b := range p.made {
		f.store.put(b.Ref, b.Plaintext)
	}
	f.sets.End(p.z, p.root, p.made)
	f.root, f.running, f.letting = p.root, nil, true
	f.verify(false)
	f.letGoAll()
	f.point()

	// Both sets are empty then, and settle checks that both charges are 0.
	f.settle()
}
