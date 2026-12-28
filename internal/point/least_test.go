package point

// Tests of the largest calls at the least B, part P6a of ADR 0068, stage 2: moves of directories between two
// very large directories, below 100 ancestors, in an inode file whose nodes are full. One goroutine runs
// points while calls wait for room, as P6c will.
//
// Spec: ADR 0068 §8 (the largest calls), §13 (What wakes a point, How much room a call asks for) and §14
// (test 13). The large trees are those of TestLargestCallsWithFullNodes in internal/change: most of their
// entries name blocks that do not exist, so a needless fetch fails.

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"

	"strata/internal/budget"
	"strata/internal/change"
	"strata/internal/dir"
	"strata/internal/inode"
	"strata/internal/seal"
	"strata/internal/tree"
	"strata/internal/vfs"
)

const (
	// testLowSlots is the number of entries that fit in a node of level 0 (ADR 0064 §2).
	testLowSlots uint64 = 1638

	// testMidNodes is the number of children of a node of level 1. Each covers testLowSlots slots.
	testMidNodes uint64 = 1024
	testMidSlots        = testMidNodes * testLowSlots

	// testTopNodes is the number of children of the top node, which has level 2.
	testTopNodes uint64 = 1100

	// testInodeSlot is the length of a block of the inode file.
	testInodeSlot uint64 = 64 * testKiB
)

// testShortHasher gives a testShort a hash below 2^27, and each other name that of testHasher.
type testShortHasher struct{}

// testShort is one of 4,096 names of 3 bytes. Their hashes ascend with i, at equal distances.
func testShort(i int) string {
	return string([]byte{'~', byte('0' + i/64), byte('0' + i%64)})
}

func (testShortHasher) DirHash(name string) uint64 {
	if len(name) == 3 && name[0] == '~' && name[1]-'0' < 64 && name[2]-'0' < 64 {
		return (uint64(name[1]-'0')*64 + uint64(name[2]-'0') + 1) << 14
	}
	return testHasher{}.DirHash(name)
}

// testInTop is record i of a block under child t of the top node of the inode file. The block is far from
// both ends of its node.
func testInTop(t, i uint64) inode.Number {
	return testAt(t*testMidSlots+100, i)
}

// testSparse makes large trees in which most entries name blocks that do not exist. Their spans and sums are
// sound, so only a fetch of such a block fails.
type testSparse struct {
	fs    *testFS
	salt  string       // of the names that are made up
	made  int          // how many names were made up
	links inode.Number // the last number of an entry that was made up

	// real has the blocks of the inode file that exist, by slot. alone is the one of which zeros let nodes
	// join at the levels 0 and 1. It is far from both ends of its node.
	real  map[uint64]seal.Name
	alone uint64
}

// name is a new name of a block that does not exist.
func (s *testSparse) name() seal.Name {
	s.made++
	return seal.Name(sha256.Sum256(fmt.Appendf(nil, "%s %d", s.salt, s.made)))
}

// put stores a block, and gives its name.
func (s *testSparse) put(k seal.Kind, plaintext []byte) seal.Name {
	r := testRefOf(k, plaintext)
	s.fs.blocks.put([]tree.Block{{Ref: r, Plaintext: plaintext}})
	return r.Name
}

// node stores a node of a file, and gives the entry that its parent has for it.
func (s *testSparse) node(level int, entries []tree.Entry) tree.Entry {
	s.fs.t.Helper()
	p, err := tree.EncodeNode(level, entries)
	s.fs.must(err)
	e := tree.Entry{Name: s.put(seal.KindIndirect, p)}
	e.Child.Entries = len(entries)
	e.Child.HoleFirst, e.Child.HoleLast = entries[0].Hole(), entries[len(entries)-1].Hole()
	for _, c := range entries {
		e.Span += c.Span
		switch {
		case c.Hole():
		case level == 0:
			e.Child.Used += c.Span
		default:
			e.Child.Used += c.Child.Used
		}
	}
	return e
}

// low is the entry of a node of level 0. It exists if it has a block that exists. If zeros in the node beside
// it let the two join, it exists too, and has one block and one hole. Else it is only a name.
func (s *testSparse) low(at uint64) tree.Entry {
	s.fs.t.Helper()
	isReal := false
	for i := range s.real {
		isReal = isReal || i/testLowSlots == at
	}
	var entries []tree.Entry
	switch {
	case s.alone > 0 && s.alone/testLowSlots == at^1:
		// Its hole lies on the side of the node with the zeros.
		entries = []tree.Entry{{Name: s.name(), Span: testInodeSlot}, {Span: (testLowSlots - 1) * testInodeSlot}}
		if at%2 == 1 {
			slices.Reverse(entries)
		}
	case isReal:
		for in := range testLowSlots {
			slot := at*testLowSlots + in
			e := tree.Entry{Span: testInodeSlot}
			if name, ok := s.real[slot]; ok {
				e.Name = name
			} else if s.alone == 0 || slot+1 != s.alone && slot != s.alone+1 {
				e.Name = s.name()
			}
			entries = append(entries, e)
		}
	default:
		full := testLowSlots * testInodeSlot
		return tree.Entry{Name: s.name(), Span: full, Child: tree.Shape{Used: full, Entries: int(testLowSlots)}}
	}
	return s.node(0, entries)
}

// mid is the entry of a node of level 1, as low is that of one of level 0. One that can join the node beside
// it has 287 children, since 1,023 and 287 are just as many as fit in one node.
func (s *testSparse) mid(at uint64) tree.Entry {
	s.fs.t.Helper()
	isReal := false
	for i := range s.real {
		isReal = isReal || i/testMidSlots == at
	}
	var entries []tree.Entry
	switch {
	case s.alone > 0 && s.alone/testMidSlots == at^1:
		// Each child has a block and a hole in turn. 62 cover two ranges, and 225 cover four.
		half := tree.Shape{Used: testLowSlots / 2 * testInodeSlot, Entries: int(testLowSlots), HoleLast: true}
		for i := range 287 {
			e := tree.Entry{Name: s.name(), Span: 4 * testLowSlots * testInodeSlot, Child: half}
			if i < 62 {
				e.Span = 2 * testLowSlots * testInodeSlot
			}
			entries = append(entries, e)
		}
	case isReal:
		for in := range testMidNodes {
			entries = append(entries, s.low(at*testMidNodes+in))
		}
	default:
		full := testMidSlots * testInodeSlot
		return tree.Entry{Name: s.name(), Span: full, Child: tree.Shape{Used: full, Entries: int(testMidNodes)}}
	}
	return s.node(1, entries)
}

// inodes makes these records the stored inode file, with three levels of nodes. alone is the only record of
// its block.
func (s *testSparse) inodes(records map[inode.Number]inode.Record, alone inode.Number) {
	s.fs.t.Helper()
	blocks := make(map[uint64][]byte)
	for n, r := range records {
		raw, err := s.fs.codec.Allocate(n, new(inode.Raw), r)
		s.fs.must(err)
		i := uint64(n) / inode.PerBlock
		if blocks[i] == nil {
			blocks[i] = make([]byte, testInodeSlot)
		}
		copy(blocks[i][uint64(n)%inode.PerBlock*inode.Size:], raw[:])
	}
	s.real = make(map[uint64]seal.Name)
	for i, p := range blocks {
		s.real[i] = s.put(seal.KindInodeFile, p)
	}
	s.alone = uint64(alone) / inode.PerBlock
	var entries []tree.Entry
	for at := range testTopNodes {
		entries = append(entries, s.mid(at))
	}
	e := s.node(2, entries)
	root := tree.Root{Size: e.Span, Used: e.Child.Used, Depth: 3, Name: e.Name}
	s.fs.store.root = inode.FileRecord{Tree: root, Inodes: 1_000_000, Bytes: 1 << 40}
}

// testCut cuts a range into equal parts, whose number is a power of two, and halves the first ones.
func testCut(r dir.Range, parts, halved int) []dir.Range {
	bits := r.Bits
	for p := parts; p > 1; p /= 2 {
		bits--
	}
	var all []dir.Range
	for i := range parts {
		start := r.Start + uint64(i)<<bits
		if i < halved {
			half := uint64(1) << (bits - 1)
			all = append(all, dir.Range{Start: start, Bits: bits - 1}, dir.Range{Start: start + half, Bits: bits - 1})
		} else {
			all = append(all, dir.Range{Start: start, Bits: bits})
		}
	}
	return all
}

// branch stores a node of a directory over r, with a child for each of ranges. The first one is first. Each
// other one is only a name, of a block with the sum other.
func (s *testSparse) branch(level int, r dir.Range, ranges []dir.Range, other dir.Sum, first dir.Child) dir.Child {
	s.fs.t.Helper()
	children := []dir.Child{first}
	for _, at := range ranges[1:] {
		children = append(children, dir.Child{Name: s.name(), Range: at, Sum: other})
	}
	sum := dir.Sum{Nodes: len(ranges)}
	for _, c := range children {
		sum.Bytes += c.Sum.Bytes
		sum.Count += c.Sum.Count
	}
	p, err := dir.EncodeNode(level, r, r == dir.Whole(), children)
	s.fs.must(err)
	return dir.Child{Name: s.put(seal.KindIndirect, p), Range: r, Sum: sum}
}

// dense is a directory with a leaf that is full of names of 3 bytes and with two full nodes on one way, below
// a top node with as many children as a directory can have there. All else is as empty as it can be without a
// join. The first name of the leaf, which it gives, is that of the directory n.
func (s *testSparse) dense(n inode.Number) (dir.Root, string) {
	s.fs.t.Helper()

	// 3,120 entries of 21 bytes fill a leaf. Two leaves of 32,761 bytes do not fit in one, and neither do two
	// nodes with 631 children. 121 is the least number of entries with so many bytes.
	const (
		names = 3120
		tops  = 88
		half  = 631
	)
	leaf := dir.Sum{Bytes: 32_761, Count: 121}
	low := dir.Sum{Nodes: half, Bytes: half * leaf.Bytes, Count: half * leaf.Count}
	mid := dir.Sum{Nodes: half, Bytes: half * low.Bytes, Count: half * low.Count}

	top := testCut(dir.Whole(), 64, tops-64)
	upper := testCut(top[0], 1024, 236)
	lower := testCut(upper[0], 1024, 236)
	entries := []dir.Entry{{Number: uint64(n), Type: vfs.TypeDir, Name: testShort(0)}}
	for i := 1; i < names; i++ {
		s.links++
		entries = append(entries, dir.Entry{Number: uint64(s.links), Type: vfs.TypeReg, Name: testShort(i)})
	}
	sum := dir.Sum{Count: names}
	for i := range entries {
		entries[i].Cookie = testShortHasher{}.DirHash(entries[i].Name) << 7
		sum.Bytes += uint64(entries[i].Size())
	}
	p, err := dir.EncodeLeaf(lower[0], entries)
	s.fs.must(err)
	node := dir.Child{Name: s.put(seal.KindDirent, p), Range: lower[0], Sum: sum}
	node = s.branch(1, upper[0], lower, leaf, node)
	node = s.branch(2, top[0], upper, low, node)
	node = s.branch(3, dir.Whole(), top, mid, node)
	return dir.Root{Size: node.Sum.Bytes, Count: node.Sum.Count, Depth: 3, Name: node.Name}, testShort(0)
}

// testLarge is a filesystem with the largest RENAME of a directory: x goes from one large directory into
// another one, onto the name of the empty directory y, whose record is the only one of its block. The new
// directory is below 100 others. Beside that there is a small directory that can move too.
type testLarge struct {
	fs          *testFS
	runner      *testRunner
	from, to    inode.Number
	x, y        inode.Number
	old, gone   string
	records     map[inode.Number]inode.Record
	small, into inode.Number
}

func testNewLarge(t *testing.T) *testLarge {
	t.Helper()
	fs := testStocked(t, testMiB)
	fs.hasher, fs.maxDirty = testShortHasher{}, budget.LeastMaxDirty(testMiB)
	l := &testLarge{fs: fs, from: testInTop(1, 0), to: testInTop(2, 0), x: testInTop(3, 0), y: testInTop(4, 0)}
	out, into, small := testInTop(7, 0), testInTop(7, 1), testInTop(7, 2)
	l.small, l.into = small, into
	l.records = map[inode.Number]inode.Record{inode.Root: testRootRecord()}
	add := func(n, parent inode.Number, root dir.Root) {
		r := testDirRecord(parent)
		r.Generation += uint64(n)
		r.Dir = root
		l.records[n] = r
	}

	oldDir := &testSparse{fs: fs, salt: "the old directory", links: testLinked}
	newDir := &testSparse{fs: fs, salt: "the new directory", links: testLinked + 1<<20}
	fromRoot, old := oldDir.dense(l.x)
	toRoot, gone := newDir.dense(l.y)
	l.old, l.gone = old, gone
	add(l.from, inode.Root, fromRoot)
	add(l.x, l.from, dir.Root{})
	add(l.to, testInTop(6, 0), toRoot)
	add(l.y, l.to, dir.Root{})
	for i := range uint64(99) {
		add(testInTop(6, i), testInTop(6, i+1), dir.Root{})
	}
	add(testInTop(6, 99), inode.Root, dir.Root{})

	// The names of the small one's parent fit in its record, so there is no block.
	dirs, err := dir.New(fs.blocks, fs.hasher)
	fs.must(err)
	entry := dir.Entry{Number: uint64(small), Type: vfs.TypeDir, Name: "small"}
	root, blocks, err := dirs.Splice(context.Background(), dir.Root{}, testChanges(fs.hasher, entry))
	fs.must(err)
	fs.blocks.put(blocks)
	add(out, inode.Root, root)
	add(into, inode.Root, dir.Root{})
	add(small, out, dir.Root{})

	file := &testSparse{fs: fs, salt: "the inode file"}
	file.inodes(l.records, l.y)
	l.runner = fs.runner()
	fs.open(nil)
	l.runner.start()
	return l
}

// rename is the step of the largest RENAME.
func (l *testLarge) rename(s *change.Step) error {
	for _, at := range []struct {
		d    inode.Number
		name string
	}{{l.from, l.old}, {l.to, l.gone}} {
		if _, ok, err := s.Lookup(at.d, at.name); err != nil {
			return err
		} else if !ok {
			return testErrGone
		}
	}
	if isBelow, err := s.IsBelow(l.to, l.x); err != nil {
		return err
	} else if isBelow {
		return vfs.ErrInval
	}
	if err := s.Unlink(l.from, l.old); err != nil {
		return err
	}
	if err := s.Link(l.to, l.gone, l.x, vfs.TypeDir); err != nil {
		return err
	}
	if err := s.Free(l.y, l.to); err != nil {
		return err
	}
	for _, n := range []inode.Number{l.x, l.from, l.to} {
		r := l.records[n]
		r.Dir = dir.Root{}
		r.Mode = 0o711
		r.Change = s.Counter()
		if n == l.x {
			r.Parent = l.to
		}
		if err := s.SetRecord(n, r); err != nil {
			return err
		}
	}
	return nil
}

// renamed is a step that changes nothing, and fails if the RENAME has not been made.
func (l *testLarge) renamed(s *change.Step) error {
	o, ok, err := s.Object(l.x)
	if err != nil {
		return err
	}
	if !ok || o.Record.Parent != l.to || o.Record.Mode != 0o711 {
		return fmt.Errorf("the record of the directory that moved is %+v, and it is there: %v", o.Record, ok)
	}
	e, ok, err := s.Lookup(l.to, l.gone)
	if err != nil {
		return err
	}
	if !ok || inode.Number(e.Number) != l.x || e.Type != vfs.TypeDir {
		return fmt.Errorf("the new name is there: %v, and names %d, want %d", ok, e.Number, l.x)
	}
	if _, ok, err := s.Lookup(l.from, l.old); err != nil || ok {
		return errors.Join(err, fmt.Errorf("the old name is there: %v", ok))
	}
	if _, ok, err := s.Object(l.y); err != nil || ok {
		return errors.Join(err, fmt.Errorf("the empty directory with the new name is there: %v", ok))
	}
	return nil
}

// cold is the Charge of a step for which nothing is held, with a room of the least B.
func (fs *testFS) cold(step func(*change.Step) error) int64 {
	fs.t.Helper()
	ctx := context.Background()
	need := fs.p.sets.NewNeed()
	defer need.Drop()
	for range 1000 {
		err := fs.p.sets.Look(ctx, need, testLeast, step)
		if err == nil {
			return need.Charge()
		}
		if !errors.Is(err, change.ErrAgain) {
			fs.t.Fatalf("Look = %v with a room of the least B and a Charge of %d, want nil or ErrAgain (ADR 0068 §8)", err, need.Charge())
		}
		for _, r := range slices.Clone(need.Refs()) {
			p, err := fs.blocks.Fetch(ctx, r)
			fs.must(err)
			need.Got(r, p)
		}
	}
	fs.t.Fatal("the step still asks for blocks after 1,000 looks (ADR 0068 §3)")
	return 0
}

// settle runs a last point, checks B, and lets new Points on the stored root look for the RENAME.
func (l *testLarge) settle() {
	fs := l.fs
	fs.t.Helper()
	fs.wantRooms("after all calls", 0)
	l.runner.wake()
	testUntil(fs.t, "a last point has stored all changes", func() bool { return fs.counts() == [2]int{} })
	l.runner.stop()
	if n := l.runner.points.Load(); n == 0 {
		fs.t.Fatal("no point was stored")
	}
	if got, want := fs.p.budget.Limit(), budget.LeastLimit(testMiB); got != want {
		fs.t.Errorf("B is %d at the end, want %d, or the test has not run at the least B (ADR 0068 §8)", got, want)
	}

	fs.onWake = nil
	fs.open(nil)
	fs.do(Call{}, l.renamed)
}

// TestLargestRenameAtTheLeastB covers ADR 0068 §8 and §14, test 13: the largest RENAME of a directory, below
// 100 ancestors, succeeds at the least B without a guess. The point after it finds every block held.
func TestLargestRenameAtTheLeastB(t *testing.T) {
	l := testNewLarge(t)
	charge := l.fs.cold(l.rename)
	t.Logf("Charge is %d", charge)
	if charge < 4_820_000 || charge > testLeast {
		t.Fatalf("Charge = %d, want about 4,830,012 and at most the least B, or the call is not the large one of ADR 0068 §8", charge)
	}
	pass := l.fs.enter(Call{})
	pass.LockMoves()
	if r := testAwait(l.fs, "the RENAME returns", testBegin(pass, l.rename)); r.err != nil {
		t.Fatalf("the RENAME = %v, want nil (ADR 0068 §8)", r.err)
	}
	pass.End()
	l.settle()
}

// TestTwoMovesAtTheLeastB covers ADR 0068 §8 and §14, test 13: two moves of directories at once, of which one
// needs most of the least B. Both get nil, whichever has the move lock first.
func TestTwoMovesAtTheLeastB(t *testing.T) {
	for _, isSmallFirst := range []bool{false, true} {
		t.Run(fmt.Sprintf("the small move has the lock first: %v", isSmallFirst), func(t *testing.T) {
			const room = 4_900_000
			l := testNewLarge(t)
			if charge := l.fs.cold(l.rename); charge < 4_820_000 || charge > room {
				t.Fatalf("Charge = %d, want about 4,830,012 and at most %d, the room of the call (ADR 0068 §8)", charge, room)
			}

			// Both sets are empty, so both calls have their room at once.
			passes := []*Pass{l.fs.enter(Call{Room: room}), l.fs.enter(Call{Room: 256 * testKiB})}
			steps := []func(*change.Step) error{l.rename, testMove(l.small, "small", testInto(l.into), testYes)}
			names := []string{"the large move", "the small move"}
			if isSmallFirst {
				slices.Reverse(passes)
				slices.Reverse(steps)
				slices.Reverse(names)
			}
			passes[0].LockMoves()
			passes[1].LockMoves()
			stop := testNewStop(t)
			first := testBegin(passes[0], stop.stopping(steps[0]))
			testGet(t, "the first move looks", stop.in)
			second := testBegin(passes[1], steps[1])
			time.Sleep(testPause)
			stop.let()
			for i, done := range []<-chan testResult{first, second} {
				r := testAwait(l.fs, names[i]+" returns", done)
				if r.err != nil {
					t.Fatalf("%s = %v, want nil (ADR 0068 §8)", names[i], r.err)
				}
				passes[i].End()
			}
			l.fs.wantParentOf(l.small, l.into)
			l.settle()
			l.fs.wantParentOf(l.small, l.into)
		})
	}
}

// wantParentOf checks the parent of a directory by a step, so also if only the stored root has it.
func (fs *testFS) wantParentOf(n, want inode.Number) {
	fs.t.Helper()
	pass := fs.enter(Call{})
	r := testAwait(fs, "a step that reads returns", testBegin(pass, func(s *change.Step) error {
		o, ok, err := s.Object(n)
		if err != nil {
			return err
		}
		if !ok || o.Record.Parent != want {
			return fmt.Errorf("the directory %d has the parent %d, want %d", n, o.Record.Parent, want)
		}
		return nil
	}))
	if r.err != nil {
		fs.t.Fatalf("Step = %v, want nil (ADR 0068 §2)", r.err)
	}
	pass.End()
}
