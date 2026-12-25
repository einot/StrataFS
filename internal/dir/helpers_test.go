package dir

// The helpers of the tests that read and change whole directories: a fake of
// tree.Blocks over a map, two hashers, and the second builder.
//
// Spec: ADR 0066 §3 (the shape that build makes), §11 (Hasher, Dirs) and §12 (the
// fake, the seam newDirs and the second builder), in
// docs/adr/0066-a-directory-is-sorted-by-a-keyed-hash-and-cut-by-halving-so-equal-entries-give-an-equal-tree.md,
// and ADR 0062 §14 for G3.object.
//
// No test of this package may call t.Parallel: some count the goroutines or the
// memory of the whole process.

import (
	"bytes"
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"maps"
	"math/rand/v2"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"strata/internal/block"
	"strata/internal/seal"
	"strata/internal/tree"
	"strata/internal/vfs"
)

// fakeG3 is G3.object of ADR 0062 §14, a plain configuration object.
const fakeG3 = "7374726174612066696c6573797374656d20636f6e66696775726174696f6e0a666f726d617420330a656e6372797074696f6e206e6f6e650a636f6d7072657373696f6e206e6f6e650a6d61782d6368756e6b20313034383537360a696420613061316132613361346135613661376138613961616162616361646165616662306231623262336234623562366237623862396261626262636264626562660a636865636b20356638313930653539623235386236663038626464626530646133376265323132636334396430303439656364316363353761633737623639643638383230330a"

var fakePlainOnce = sync.OnceValue(func() seal.Sealer {
	object, err := hex.DecodeString(fakeG3)
	if err != nil {
		panic(fmt.Sprintf("the test has a wrong G3.object: %v", err))
	}
	s, err := seal.UnlockPlain(object)
	if err != nil {
		panic(fmt.Sprintf("UnlockPlain of G3.object of ADR 0062 §14 = %v, want a sealer", err))
	}
	return s
})

// fakePlain is the plain sealer of G3.object of ADR 0062 §14. Its DirHash gives H5 to
// H8, and the names in D1 and D2 are its names.
func fakePlain() seal.Sealer {
	return fakePlainOnce()
}

// fakeRef is the Ref of a block in the filesystem of fakePlain.
func fakeRef(k seal.Kind, plaintext []byte) (block.Ref, error) {
	name, err := fakePlain().Name(k, plaintext)
	if err != nil {
		return block.Ref{}, err
	}
	return block.Ref{Kind: k, Name: name}, nil
}

// fakeHasher is a Hasher from a table. A name that is not in it panics.
type fakeHasher map[string]uint64

func (h fakeHasher) DirHash(name string) uint64 {
	hash, ok := h[name]
	if !ok {
		panic(fmt.Sprintf("the test gave no hash for the name %q", name))
	}
	return hash
}

// fakeBlocks is a tree.Blocks over a map. It is safe for many goroutines.
type fakeBlocks struct {
	mu      sync.Mutex
	blocks  map[block.Ref][]byte
	errs    map[block.Ref]error
	spoiled map[block.Ref][]byte
	do      func(ctx context.Context, r block.Ref)

	counts map[block.Ref]int
	now    int
	peak   int
}

func newFakeBlocks() *fakeBlocks {
	return &fakeBlocks{
		blocks:  make(map[block.Ref][]byte),
		errs:    make(map[block.Ref]error),
		spoiled: make(map[block.Ref][]byte),
		counts:  make(map[block.Ref]int),
	}
}

func (f *fakeBlocks) Name(k seal.Kind, plaintext []byte) (block.Ref, error) {
	return fakeRef(k, plaintext)
}

// Fetch gives a copy of a block, and counts the call. An ended ctx comes first, then
// what fail and spoil said, and then the map.
func (f *fakeBlocks) Fetch(ctx context.Context, r block.Ref) ([]byte, error) {
	f.mu.Lock()
	f.counts[r]++
	f.now++
	f.peak = max(f.peak, f.now)
	do := f.do
	f.mu.Unlock()

	// Deferred, so that a panic of do counts as an end too.
	defer func() {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.now--
	}()

	if do != nil {
		do(ctx, r)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.errs[r]; err != nil {
		return nil, err
	}
	if p, ok := f.spoiled[r]; ok {
		return bytes.Clone(p), nil
	}
	p, ok := f.blocks[r]
	if !ok {
		return nil, &block.Error{Op: "fetch", Ref: r, Err: fmt.Errorf("%w: the fake does not have it", block.ErrMissing)}
	}
	return bytes.Clone(p), nil
}

// put adds blocks.
func (f *fakeBlocks) put(blocks map[block.Ref][]byte) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for r, p := range blocks {
		f.blocks[r] = bytes.Clone(p)
	}
}

// store adds blocks.
func (f *fakeBlocks) store(blocks []tree.Block) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, b := range blocks {
		f.blocks[b.Ref] = bytes.Clone(b.Plaintext)
	}
}

// fail makes Fetch of r give err from now on. A nil err ends it.
func (f *fakeBlocks) fail(r block.Ref, err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.errs[r] = err
}

// spoil makes Fetch of r give these bytes from now on.
func (f *fakeBlocks) spoil(r block.Ref, plaintext []byte) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.spoiled[r] = bytes.Clone(plaintext)
}

// onFetch runs do in every Fetch before the answer, outside the lock. A nil do ends it.
func (f *fakeBlocks) onFetch(do func(ctx context.Context, r block.Ref)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.do = do
}

// fetched is how often each block was asked for since the last reset.
func (f *fakeBlocks) fetched() map[block.Ref]int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return maps.Clone(f.counts)
}

// most is the most Fetch calls at one time since the last reset.
func (f *fakeBlocks) most() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.peak
}

// reset forgets what fetched and most say, and nothing else.
func (f *fakeBlocks) reset() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.counts = make(map[block.Ref]int)
	f.peak = f.now
}

// build is the second builder of ADR 0066 §12: the root and all blocks of a directory
// with these entries, straight from §3. The entries ascend by cookie.
//
// tripCut gives the cells of a level: from Ω down by halves, the first ranges that fit
// and hold something. Those are the longest ones.
func build(entries []Entry, l limits) (Root, map[block.Ref][]byte) {
	for i := 1; i < len(entries); i++ {
		if entries[i].Cookie <= entries[i-1].Cookie {
			panic(fmt.Sprintf("build: the cookie %#x of entry %d is not above the one before it", entries[i].Cookie, i))
		}
	}
	blocks := make(map[block.Ref][]byte)
	add := func(k seal.Kind, plaintext []byte, err error) seal.Name {
		if err != nil {
			panic(fmt.Sprintf("build: the encoder refuses a block of the kind %v: %v", k, err))
		}
		ref, err := fakeRef(k, plaintext)
		if err != nil {
			panic(fmt.Sprintf("build: no name for a block of the kind %v: %v", k, err))
		}
		blocks[ref] = plaintext
		return ref.Name
	}

	// The Empty and the Inline form (§2) have no block.
	sum := tripSumOf(entries)
	root := Root{Size: sum.Bytes, Count: sum.Count}
	if sum.Bytes <= 96 {
		copy(root.Inline[:], tripRawEntries(entries))
		return root, blocks
	}

	// "Level 0. A range fits if its entries have at most 65,520 bytes."
	var cells []Child
	tripCut(tripOmega, entries,
		func(e Entry) uint64 { return e.Cookie >> 7 },
		func(in []Entry) bool { return tripSumOf(in).Bytes <= uint64(l.leaf) },
		func(r Range, in []Entry) {
			p, err := encodeLeaf(r, in, l)
			cells = append(cells, Child{Name: add(seal.KindDirent, p, err), Range: r, Sum: tripSumOf(in)})
		})

	// "The levels end at the first one where Ω is a cell."
	level := 0
	for cells[0].Range != tripOmega {
		level++
		if level > 3 {
			panic("build: the tree needs more than 3 levels of nodes")
		}
		// "Level n above it. A range fits if it touches at most 1,260 cells of level n - 1."
		below := cells
		cells = nil
		tripCut(tripOmega, below,
			func(c Child) uint64 { return c.Range.Start },
			func(in []Child) bool { return len(in) <= l.node },
			func(r Range, in []Child) {
				p, err := encodeNode(level, r, r == tripOmega, in, l)
				cells = append(cells, Child{Name: add(seal.KindIndirect, p, err), Range: r, Sum: tripSumOfChildren(in)})
			})
	}
	root.Depth, root.Name = uint32(level), cells[0].Name
	return root, blocks
}

// fakeBlock is one block of a tree, as its parent describes it.
type fakeBlock struct {
	ref      block.Ref
	level    int
	r        Range
	top      bool
	sum      Sum     // of a top node too, with its true number of children
	entries  []Entry // of a leaf
	children []Child // of a node
}

// blocksOf lists the blocks of a tree that build made, or Splice: each node before what
// is below it, ascending by range. It gives nothing for the Empty and the Inline form.
// It fails t if a block is missing or a decoder refuses it.
func blocksOf(t testing.TB, r Root, blocks map[block.Ref][]byte, l limits) []fakeBlock {
	t.Helper()
	if r.Name == (seal.Name{}) {
		return nil
	}
	var list []fakeBlock
	var visit func(name seal.Name, want Expect)
	visit = func(name seal.Name, want Expect) {
		b := fakeBlock{ref: block.Ref{Kind: seal.KindIndirect, Name: name}, level: want.Level, r: want.Range, top: want.Top, sum: want.Sum}
		if want.Level == 0 {
			b.ref.Kind = seal.KindDirent
		}
		p, ok := blocks[b.ref]
		if !ok {
			t.Fatalf("the tree has no block %v of level %d for %+v", b.ref, b.level, b.r)
		}
		var err error
		if want.Level == 0 {
			b.entries, err = decodeLeaf(p, want, l)
		} else {
			b.children, err = decodeNode(p, want, l)
			b.sum.Nodes = len(b.children)
		}
		if err != nil {
			t.Fatalf("the decoder refuses the block %v with %+v, as its parent says: %v (ADR 0066 §9)", b.ref, want, err)
		}
		list = append(list, b)
		for _, c := range b.children {
			visit(c.Name, Expect{Level: want.Level - 1, Range: c.Range, Sum: c.Sum})
		}
	}
	visit(r.Name, tripExpect(int(r.Depth), tripOmega, true, Sum{Bytes: r.Size, Count: r.Count}))
	return list
}

// fakeIn says whether hash is in r. It does not use Range.Contains.
func fakeIn(r Range, hash uint64) bool {
	return hash >= r.Start && hash-r.Start < uint64(1)<<r.Bits
}

// fakeLast is the last cookie of r.
func fakeLast(r Range) uint64 {
	end := r.Start + uint64(1)<<r.Bits
	return end<<7 - 1
}

// fakeDir is a directory that build made, in a fake of its own.
type fakeDir struct {
	what    string
	l       limits
	entries []Entry
	hasher  fakeHasher
	root    Root
	blocks  map[block.Ref][]byte
	list    []fakeBlock
	fake    *fakeBlocks
	dirs    *Dirs
}

func fakeNewDir(t testing.TB, what string, entries []Entry, h fakeHasher, l limits) *fakeDir {
	t.Helper()
	d := &fakeDir{what: what, l: l, entries: entries, hasher: h, fake: newFakeBlocks()}
	d.root, d.blocks = build(entries, l)
	d.list = blocksOf(t, d.root, d.blocks, l)
	d.fake.put(d.blocks)
	d.dirs = d.over(t, d.fake)
	return d
}

// over is a Dirs with the hasher and the limits of d, over other blocks.
func (d *fakeDir) over(t testing.TB, b tree.Blocks) *Dirs {
	t.Helper()
	dirs, err := newDirs(b, d.hasher, d.l)
	if err != nil {
		t.Fatalf("%s: newDirs with %+v = %v, want a *Dirs (ADR 0066 §12)", d.what, d.l, err)
	}
	return dirs
}

// leaves is the leaves of d, ascending.
func (d *fakeDir) leaves() []fakeBlock {
	var leaves []fakeBlock
	for _, b := range d.list {
		if b.level == 0 {
			leaves = append(leaves, b)
		}
	}
	return leaves
}

// fakeEntries is entries with these hashes, ascending. One hash in five has up to group
// names. No two names are equal, and none has more than 60 bytes.
func fakeEntries(rng *rand.Rand, hashes []uint64, group int) ([]Entry, fakeHasher) {
	hashes = slices.Clone(hashes)
	slices.Sort(hashes)
	h := make(fakeHasher)
	var entries []Entry
	for _, hash := range slices.Compact(hashes) {
		n := 1
		if rng.IntN(5) == 0 {
			n = 1 + rng.IntN(group)
		}
		places := rng.Perm(group)[:n]
		slices.Sort(places)
		for _, c := range places {
			name := fmt.Sprintf("%04x", len(entries)) + strings.Repeat("x", rng.IntN(57))
			h[name] = hash
			number := uint64(2 + len(entries))
			entries = append(entries, Entry{Cookie: hash<<7 | uint64(c), Number: number, Type: vfs.TypeReg, Name: name})
		}
	}
	return entries, h
}

// fakeSmall is small limits, with which few entries make a deep tree. A leaf can hold a
// whole group of the longest names of fakeEntries, as ADR 0066 §12 asks.
var fakeSmall = limits{leaf: 300, node: 3, group: 3}

// fakeRandomDir is a random directory in the Leaf form for a depth of 0, and else a tree
// of that depth. With gaps, some hashes are in the range of no leaf. Without, none is.
func fakeRandomDir(t testing.TB, seed uint64, depth int, gaps bool) *fakeDir {
	t.Helper()
	for try := range uint64(20000) {
		rng := rand.New(rand.NewPCG(seed, try))
		hash := tripHashes(rng, tripOmega)
		if gaps {
			var near []func() uint64
			for range 2 + rng.IntN(4) {
				near = append(near, tripHashes(rng, tripRange(rng, uint8(40+rng.IntN(12)))))
			}
			hash = func() uint64 { return near[rng.IntN(len(near))]() }
		}
		hashes := make([]uint64, 3+rng.IntN([]int{8, 16, 40, 100}[depth]))
		for i := range hashes {
			hashes[i] = max(hash(), 1)
		}
		entries, h := fakeEntries(rng, hashes, fakeSmall.group)
		if tripSumOf(entries).Bytes <= 96 {
			continue
		}
		shape := tripShape(entries, fakeSmall)
		var covered uint64
		for _, r := range shape[0] {
			covered += uint64(1) << r.Bits
		}
		if len(shape) != depth+1 || gaps != (covered < 1<<56) {
			continue
		}
		return fakeNewDir(t, fmt.Sprintf("seed %d, %d, depth %d, gaps %v", seed, try, depth, gaps), entries, h, fakeSmall)
	}
	t.Fatalf("no directory of depth %d with gaps %v from the seed %d: the test must look at others", depth, gaps, seed)
	return nil
}

// fakeForms is a directory of each form of ADR 0066 §2: Empty, Inline, Leaf, and trees of
// each depth, with and without gaps between the leaves.
func fakeForms(t testing.TB) []*fakeDir {
	t.Helper()
	inline := []Entry{rootEntry(5, 0, "a"), rootEntry(5, 2, "b"), rootEntry(1<<55, 1, "c")}
	dirs := []*fakeDir{
		fakeNewDir(t, "the Empty form", nil, fakeHasher{}, fakeSmall),
		fakeNewDir(t, "the Inline form", inline, fakeHasher{"a": 5, "b": 5, "c": 1 << 55}, fakeSmall),
		fakeRandomDir(t, 100, 0, false),
	}
	for depth := 1; depth <= 3; depth++ {
		dirs = append(dirs, fakeRandomDir(t, 200, depth, false), fakeRandomDir(t, 300, depth, true))
	}
	return dirs
}

// fakeDamage is a way in which one block can be bad.
type fakeDamage string

const (
	fakeMissing fakeDamage = "missing"
	fakeFailing fakeDamage = "failing" // an error of the store, which is not remembered
	fakeSpoiled fakeDamage = "spoiled" // the bytes break RuleMagic
	fakeNewer   fakeDamage = "newer"   // the bytes have the version fakeLater
)

var fakeDamages = []fakeDamage{fakeMissing, fakeFailing, fakeSpoiled, fakeNewer}

// fakeLater is the version of each block that a test makes with a version that strata does
// not know (ADR 0067 §3).
const fakeLater = 2

// damaged is the blocks of d, of which one is bad. right says whether an error is the one
// that this block must give.
func (d *fakeDir) damaged(ref block.Ref, how fakeDamage) (f *fakeBlocks, right func(error) bool) {
	f = newFakeBlocks()
	blocks := maps.Clone(d.blocks)
	switch how {
	case fakeMissing:
		delete(blocks, ref)
		right = func(err error) bool {
			var e *block.Error
			return errors.Is(err, block.ErrMissing) && errors.As(err, &e) && e.Ref == ref
		}
	case fakeFailing:
		var down error = &block.Error{Op: "fetch", Ref: ref, Err: errors.New("the store is down")}
		f.fail(ref, down)
		right = func(err error) bool { return err == down }
	case fakeSpoiled:
		p := bytes.Clone(d.blocks[ref])
		p[0] = 'X'
		f.spoil(ref, p)
		right = func(err error) bool { return fakeMalformed(err, ref, RuleMagic) }
	case fakeNewer:
		p := bytes.Clone(d.blocks[ref])
		p[4] = fakeLater
		f.spoil(ref, p)
		right = func(err error) bool { return fakeMalformed(err, ref, RuleVersion) }
	}
	f.put(blocks)
	return f, right
}

// fakeMalformed says whether err is a *MalformedError with this Ref and rule. For
// RuleVersion, the version must be fakeLater.
func fakeMalformed(err error, ref block.Ref, rule Rule) bool {
	var m *MalformedError
	if !errors.As(err, &m) || m == nil || m.Ref != ref || m.Rule != rule {
		return false
	}
	return fakeSort(err, fakeLater) == ""
}

// fakeSort says what is wrong with the sort of an error that has a *MalformedError, or "".
// For RuleVersion it must match seal.ErrNewer and have the version that the block says.
// For every other rule it must match ErrMalformed and have the Version 0. It must never
// match both (ADR 0067 §3, §12).
func fakeSort(err error, version uint8) string {
	var m *MalformedError
	if !errors.As(err, &m) || m == nil {
		return "it is no *MalformedError"
	}
	newer := m.Rule == RuleVersion
	if !newer {
		version = 0
	}
	switch {
	case errors.Is(err, seal.ErrNewer) != newer:
		return fmt.Sprintf("it matches seal.ErrNewer: %v, want %v for the rule %v", !newer, newer, m.Rule)
	case errors.Is(err, ErrMalformed) == newer:
		return fmt.Sprintf("it matches ErrMalformed: %v, want %v for the rule %v", newer, !newer, m.Rule)
	case m.Version != version:
		return fmt.Sprintf("it has the Version %d, want %d for the rule %v", m.Version, version, m.Rule)
	}
	return ""
}

// fakeVersion is the version that a block says, or 0 if it is too short to say one.
func fakeVersion(p []byte) uint8 {
	if len(p) < 5 {
		return 0
	}
	return p[4]
}

// fakeOtherHash is a hash that is not hash, directly beside it.
func fakeOtherHash(hash uint64) uint64 {
	if hash == 1<<56-1 {
		return hash - 1
	}
	return hash + 1
}

// fakeCaught runs call, and gives the value of its panic. It is nil if there was none.
func fakeCaught(call func()) (value any) {
	defer func() { value = recover() }()
	call()
	return nil
}

// fakeNoGoroutines checks that there are no more goroutines than before. One that ends
// can still be counted for a moment, so it looks again until a deadline.
func fakeNoGoroutines(t testing.TB, what string, before int) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for runtime.NumGoroutine() > before {
		if time.Now().After(deadline) {
			t.Errorf("%s: there are %d goroutines after the call, want the %d from before (ADR 0066 §11)", what, runtime.NumGoroutine(),
				before)
			return
		}
		runtime.Gosched()
	}
}
