package dir

// Tests of Missing, part P4b of ADR 0068: of §14 the test 2 for one directory, and the
// rules of §3 and §13 (Missing in internal/dir, and What holds for both). The shape of a
// tree is that of ADR 0066 §3, the rules of a block are in its §9, and what Splice needs is
// in its §11.
//
// The right trees come from the second builder, build. What Missing must need, and the
// Splits, come from missTestShape, which works them out from the list of the entries alone.

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"math/rand/v2"
	"slices"
	"sort"
	"strings"
	"sync"
	"testing"

	"strata/internal/block"
	"strata/internal/seal"
)

const (
	// missTestSeed is the first half of the seed of all random choices of this file. The
	// second half is the stream, which is in each failure.
	missTestSeed = 68004

	// The histories of TestMissingHeldIsEnough, for each of its small limits and for the
	// real ones, and the number of points in each.
	missTestSmallHistories = 50
	missTestRealHistories  = 3
	missTestPoints         = 4

	// The histories of TestMissingAtTheLimits, for each of its limits.
	missTestLimitHistories = 600

	// The histories of TestMissingTwoSets, for each of its limits, and the seals in each.
	missTestSetHistories = 80
	missTestSeals        = 3
)

// The cases that the random histories must meet.
const (
	missTestMany      = "many removals in one point"
	missTestTwoLevels = "a join of nodes above a join one level lower"
	missTestOneChild  = "a node with one child goes or changes"
	missTestCameBack  = "a name comes into an emptied half on the new root"
	missTestRecord    = "a directory goes back into its record"
	missTestEmpty     = "a directory becomes empty"
)

var missTestCases = []string{missTestMany, missTestTwoLevels, missTestOneChild, missTestCameBack, missTestRecord, missTestEmpty}

// missTestDuring is the case that TestMissingTwoSets must meet. Only there steps come while a
// point runs.
const missTestDuring = "a name comes during the point into a half that this point empties"

// missTestAround is the range of 2^bits hashes that holds hash.
func missTestAround(hash uint64, bits uint8) Range {
	return Range{Start: hash >> bits << bits, Bits: bits}
}

// missTestMeet says whether two ranges have a hash in common. One then holds the other.
func missTestMeet(a, b Range) bool {
	if a.Bits < b.Bits {
		a, b = b, a
	}
	return cutHolds(a, b.Start)
}

// missTestShape is the reference: which ranges of a directory are split at which level. It
// knows only the hashes and the sizes of the entries.
type missTestShape struct {
	l limits

	// hashes ascend, and sizes[i] is the bytes of the first i entries.
	hashes []uint64
	sizes  []uint64

	// mids has the middle of each split range by level, ascending. A middle belongs to one
	// range only. It is inside each longer range around that one, and inside no other.
	mids [MaxDepth][]uint64

	// omega is the number of blocks of each level.
	omega [MaxDepth + 1]int
}

func missTestShapeOf(l limits, n int, at func(i int) (hash uint64, size int)) *missTestShape {
	s := &missTestShape{l: l, hashes: make([]uint64, n), sizes: make([]uint64, n+1)}
	for i := range n {
		hash, size := at(i)
		s.hashes[i] = hash
		s.sizes[i+1] = s.sizes[i] + uint64(size)
	}
	s.omega = s.visit(Whole(), 0, n)
	for level := range s.mids {
		slices.Sort(s.mids[level])
	}
	return s
}

func missTestShapeOfEntries(l limits, entries []Entry) *missTestShape {
	return missTestShapeOf(l, len(entries), func(i int) (uint64, int) {
		return entries[i].Cookie >> 7, 18 + len(entries[i].Name)
	})
}

// visit gives the number of blocks of each level in r, which has the entries from from to
// to: 0 if there are none, 1 if they fit, and else those of both halves (ADR 0066 §3).
func (s *missTestShape) visit(r Range, from, to int) (n [MaxDepth + 1]int) {
	if from == to {
		return n
	}
	if s.sizes[to]-s.sizes[from] <= uint64(s.l.leaf) {
		for level := range n {
			n[level] = 1
		}
		return n
	}
	if r.Bits == 0 {
		panic("the test made a single hash that does not fit in one leaf")
	}
	low, high := tripHalves(r)
	mid := from + sort.Search(to-from, func(i int) bool { return s.hashes[from+i] >= high.Start })
	a, b := s.visit(low, from, mid), s.visit(high, mid, to)
	for level := range n {
		if level > 0 && n[level-1] <= s.l.node {
			n[level] = 1
			continue
		}
		n[level] = a[level] + b[level]
		if level < MaxDepth && from < mid && mid < to {
			s.mids[level] = append(s.mids[level], high.Start)
		}
	}
	return n
}

// deep says whether the directory needs a level above MaxDepth.
func (s *missTestShape) deep() bool {
	return s.omega[MaxDepth] > 1
}

// in gives the entries in r, from the first index to the second one without it.
func (s *missTestShape) in(r Range) (from, to int) {
	from, _ = slices.BinarySearch(s.hashes, r.Start)
	to, _ = slices.BinarySearch(s.hashes, r.Start+uint64(1)<<r.Bits)
	return from, to
}

// sum gives the bytes and the number of the entries in r, and by level the split ranges in it.
func (s *missTestShape) sum(r Range) (size, count int64, splits [MaxDepth]int64) {
	from, to := s.in(r)
	for level, mids := range s.mids {
		first, _ := slices.BinarySearch(mids, r.Start+1)
		end, _ := slices.BinarySearch(mids, r.Start+uint64(1)<<r.Bits)
		splits[level] = int64(max(end-first, 0))
	}
	return int64(s.sizes[to] - s.sizes[from]), int64(to - from), splits
}

// blocks is the number of blocks of a level below MaxDepth that r touches.
func (s *missTestShape) blocks(level int, r Range) int64 {
	_, count, splits := s.sum(r)
	if count == 0 {
		return 0
	}
	return splits[level] + 1
}

func (s *missTestShape) fits(level int, r Range) bool {
	size, _, _ := s.sum(r)
	return size <= int64(s.l.leaf) || level > 0 && s.blocks(level-1, r) <= int64(s.l.node)
}

func (s *missTestShape) split(level int, r Range) bool {
	if r.Bits == 0 {
		return false
	}
	_, found := slices.BinarySearch(s.mids[level], r.Start+uint64(1)<<(r.Bits-1))
	return found
}

// longest is the longest range around hash that fits in one block of the level.
func (s *missTestShape) longest(level int, hash uint64) Range {
	for bits := uint8(56); bits > 0; bits-- {
		if r := missTestAround(hash, bits); s.fits(level, r) {
			return r
		}
	}
	return missTestAround(hash, 0)
}

// missTestExpect is the Splits of a step that leads from was to is.
func missTestExpect(was, is *missTestShape, step []Change) []Splits {
	want := make([]Splits, len(step))
	for i, c := range step {
		for bits := uint8(1); bits <= 56; bits++ {
			r := missTestAround(c.Cookie>>7, bits)
			if i > 0 && cutHolds(r, step[i-1].Cookie>>7) {
				// This range and each longer one hold an earlier change too.
				break
			}
			for level := range MaxDepth {
				before, now := was.split(level, r), is.split(level, r)
				if now && !before {
					want[i].Made[level] |= 1 << bits
				}
				if before && !now {
					want[i].Undone[level] |= 1 << bits
				}
			}
		}
	}
	return want
}

// missTestNet is what a caller keeps of the Splits of its steps: by level and range a net of
// -1 or 1. A range whose net is 0 is not in it.
type missTestNet [MaxDepth]map[Range]int

func missTestNewNet() missTestNet {
	var n missTestNet
	for level := range n {
		n[level] = make(map[Range]int)
	}
	return n
}

// add says whether the net of the range is still -1, 0 or 1.
func (n missTestNet) add(level int, r Range, by int) bool {
	now := n[level][r] + by
	if now == 0 {
		delete(n[level], r)
	} else {
		n[level][r] = now
	}
	return -1 <= now && now <= 1
}

func (n missTestNet) take(step []Change, splits []Splits) bool {
	right := true
	for i, s := range splits {
		for level := range MaxDepth {
			for bits := range uint8(57) {
				r := missTestAround(step[i].Cookie>>7, bits)
				if s.Made[level]>>bits&1 == 1 {
					right = n.add(level, r, 1) && right
				}
				if s.Undone[level]>>bits&1 == 1 {
					right = n.add(level, r, -1) && right
				}
			}
		}
	}
	return right
}

func (n missTestNet) join(other missTestNet) bool {
	right := true
	for level := range other {
		for r, by := range other[level] {
			right = n.add(level, r, by) && right
		}
	}
	return right
}

func (n missTestNet) sum(in Range) (splits [MaxDepth]int64) {
	for level := range n {
		for r, by := range n[level] {
			if r.Bits <= in.Bits && cutHolds(in, r.Start) {
				splits[level] += int64(by)
			}
		}
	}
	return splits
}

// missTestNever is the tree.Blocks of the Dirs whose Missing is called. Missing calls
// neither method.
type missTestNever struct{ t *testing.T }

func (n missTestNever) Name(k seal.Kind, _ []byte) (block.Ref, error) {
	n.t.Errorf("Missing calls Name for a block of kind %v, want never (ADR 0068 §13)", k)
	return block.Ref{}, errors.New("a call of Name")
}

func (n missTestNever) Fetch(_ context.Context, r block.Ref) ([]byte, error) {
	n.t.Errorf("Missing calls Fetch for %v, want never (ADR 0068 §13)", r)
	return nil, errors.New("a call of Fetch")
}

// missTestStore is the tree.Blocks of a point. It has only the held blocks, and notes each
// fetch of another one.
type missTestStore struct {
	mu    sync.Mutex
	held  map[block.Ref][]byte
	lacks []block.Ref
}

func (s *missTestStore) Name(k seal.Kind, p []byte) (block.Ref, error) {
	return fakeRef(k, p)
}

func (s *missTestStore) Fetch(_ context.Context, r block.Ref) ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, ok := s.held[r]
	if !ok {
		s.lacks = append(s.lacks, r)
		return nil, &block.Error{Op: "fetch", Ref: r, Err: fmt.Errorf("%w: not held", block.ErrMissing)}
	}
	return p, nil
}

// give makes held the only blocks that the store has.
func (s *missTestStore) give(held map[block.Ref][]byte) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.held, s.lacks = held, nil
}

func (s *missTestStore) lacked() []block.Ref {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.lacks)
}

func missTestDirs(t *testing.T, h Hasher, l limits) *Dirs {
	t.Helper()
	d, err := newDirs(missTestNever{t}, h, l)
	if err != nil {
		t.Fatalf("newDirs with %+v = %v, want no error (ADR 0066 §12)", l, err)
	}
	return d
}

// missTestBlock is a block that the caller of Missing has.
type missTestBlock struct {
	p      []byte
	judged bool
}

// missTestRun is what the calls of one step gave.
type missTestRun struct {
	// rounds has what each call named, and absent those of it that do not exist.
	rounds [][]block.Ref
	absent []block.Ref

	// asked has the blocks for which the last call asked held.
	asked map[block.Ref]bool

	splits []Splits
	err    error

	// wrong says how a call broke the contract, or is empty.
	wrong string
}

func (run missTestRun) named() []block.Ref {
	return slices.Concat(run.rounds...)
}

func missTestSameRounds(a, b [][]block.Ref) bool {
	return slices.EqualFunc(a, b, slices.Equal[[]block.Ref])
}

// missTestLoop calls Missing until it names nothing or gives an error, as a step does (ADR
// 0068 §3). It puts what each call names into held, if fetch has it.
func missTestLoop(d *Dirs, old Root, sets func(Range) Sums, step []Change, held map[block.Ref]*missTestBlock,
	fetch func(r block.Ref) []byte) (run missTestRun) {
	most := 4 * (int(old.Depth) + 2)
	given := slices.Clone(step)
	for {
		run.asked = make(map[block.Ref]bool)
		need, splits, err := d.Missing(old, sets, step, func(r block.Ref) ([]byte, bool) {
			run.asked[r] = true
			if b := held[r]; b != nil {
				return b.p, b.judged
			}
			return nil, false
		})
		run.err = err
		switch {
		case !slices.Equal(step, given):
			run.wrong = "Missing changed the step of its caller"
		case err != nil && (need != nil || splits != nil):
			run.wrong = fmt.Sprintf("with the error %v Missing gives %v and %v, want nil and nil", err, need, splits)
		case err == nil && len(need) > 0 && splits != nil:
			run.wrong = fmt.Sprintf("Missing names %v and gives the Splits %v, want nil", need, splits)
		case err == nil && len(need) == 0 && len(splits) != len(step):
			run.wrong = fmt.Sprintf("Missing gives %d Splits for %d changes, want one for each", len(splits), len(step))
		case len(need) > 0 && len(run.rounds) == most:
			run.wrong = fmt.Sprintf("%d calls each named a block, want at most %d for a depth of %d", most+1, most, old.Depth)
		}
		if run.wrong != "" || err != nil {
			return run
		}
		for r := range run.asked {
			if b := held[r]; b != nil {
				b.judged = true
			}
		}
		if len(need) == 0 {
			run.splits = splits
			return run
		}

		run.rounds = append(run.rounds, need)
		seen, found := make(map[block.Ref]bool), false
		for _, r := range need {
			switch p := fetch(r); {
			case held[r] != nil || seen[r]:
				run.wrong = fmt.Sprintf("Missing names %v, which is held or is named twice", r)
			case !run.asked[r]:
				run.wrong = fmt.Sprintf("Missing names %v, and did not ask held for it", r)
			case p == nil:
				run.absent = append(run.absent, r)
			default:
				held[r] = &missTestBlock{p: bytes.Clone(p)}
				found = true
			}
			seen[r] = true
		}
		if run.wrong == "" && !found {
			run.wrong = fmt.Sprintf("Missing names only blocks that do not exist: %v", need)
		}
		if run.wrong != "" {
			return run
		}
	}
}

// missTestSet is a set of changes: the net of the Splits of its steps, the blocks for which
// the last calls of its steps asked, and the cookies that they changed.
type missTestSet struct {
	net     missTestNet
	asked   map[block.Ref]bool
	cookies map[uint64]bool
}

func missTestNewSet() missTestSet {
	return missTestSet{net: missTestNewNet(), asked: make(map[block.Ref]bool), cookies: make(map[uint64]bool)}
}

// missTestDir is a directory that changes step by step, with a point after some steps. It
// keeps the entries itself.
type missTestDir struct {
	t    *testing.T
	name string
	r    *rand.Rand
	m    *cutMaker
	l    limits

	// rich is true if other blocks are held too than those that Missing named. A point never
	// has more than the blocks for which the steps asked.
	rich bool

	// own is true if the Splits in the sums come from those that Missing gave.
	own bool

	// Missing is called on looks, and Splice and Check on points, which reads from store.
	looks  *Dirs
	points *Dirs
	store  *missTestStore
	seen   map[string]int

	// The stored directory. grown has the ranges that the last point made longer, each with
	// the one from before.
	stored []Entry
	root   Root
	list   []fakeBlock
	places map[block.Ref]fakeBlock
	was    *missTestShape
	grown  [][2]Range

	// The directory with all steps, the entries that steps removed, and the steps since the
	// stored root.
	now     []Entry
	is      *missTestShape
	removed []Entry
	steps   [][]Change

	// content has the blocks of all trees of the history, and held what the caller has now.
	content map[block.Ref][]byte
	held    map[block.Ref]*missTestBlock

	// sealed is the sealed set, and live the other one. While begun is true, a point of the
	// sealed set runs, and atSeal has the entries at the seal.
	sealed missTestSet
	live   missTestSet
	begun  bool
	atSeal []Entry
}

func missTestOpen(t *testing.T, name string, r *rand.Rand, m *cutMaker, l limits, entries []Entry, seen map[string]int) *missTestDir {
	t.Helper()
	entries = slices.Clone(entries)
	slices.SortFunc(entries, func(a, b Entry) int { return cmp.Compare(a.Cookie, b.Cookie) })
	h := &missTestDir{t: t, name: name, r: r, m: m, l: l, seen: seen, store: &missTestStore{}}
	h.looks = missTestDirs(t, m.h, l)
	points, err := newDirs(h.store, m.h, l)
	if err != nil {
		t.Fatalf("%s: newDirs = %v, want no error (ADR 0066 §12)", name, err)
	}
	h.points = points
	h.content = make(map[block.Ref][]byte)
	h.held = make(map[block.Ref]*missTestBlock)
	h.sealed, h.live = missTestNewSet(), missTestNewSet()
	h.now, h.is = entries, missTestShapeOfEntries(l, entries)
	root, blocks := build(entries, l)
	h.move(entries, root, blocks, blocksOf(t, root, blocks, l))
	return h
}

// missTestHand is a directory for a case that was worked out by hand.
func missTestHand(t *testing.T, name string, m *cutMaker, l limits, entries ...Entry) *missTestDir {
	t.Helper()
	return missTestOpen(t, name, rand.New(rand.NewPCG(missTestSeed, 1)), m, l, entries, make(map[string]int))
}

// text says where these blocks are.
func (h *missTestDir) text(refs []block.Ref) string {
	var words []string
	for _, r := range refs {
		if b, ok := h.places[r]; ok {
			words = append(words, fmt.Sprintf("the block of level %d with %+v", b.level, b.r))
		} else {
			words = append(words, fmt.Sprintf("%v, which is not in the stored tree", r))
		}
	}
	if len(words) == 0 {
		return "nothing"
	}
	return strings.Join(words, ", ")
}

// fail ends the test with all that is needed to work the case out by hand.
func (h *missTestDir) fail(format string, args ...any) {
	h.t.Helper()
	var b strings.Builder
	for i, e := range h.stored {
		if i == 200 {
			fmt.Fprintf(&b, " and %d more", len(h.stored)-i)
			break
		}
		fmt.Fprintf(&b, " %#x/%d:%d", e.Cookie>>7, e.Cookie&127, e.Size())
	}
	b.WriteString("\nthe steps since then, each with the bytes from before and after:")
	for _, step := range h.steps {
		b.WriteString("\n ")
		for i, c := range step {
			if i == 60 {
				fmt.Fprintf(&b, " and %d more", len(step)-i)
				break
			}
			fmt.Fprintf(&b, " %#x/%d:%d>%d", c.Cookie>>7, c.Cookie&127, c.Old.Size(), c.New.Size())
		}
	}
	h.t.Fatalf("%s (ADR 0068 §3, §13, §14 test 2)\n%s, seed %d, limits %+v, a point of a sealed set runs: %v\nthe stored root is %s\n"+
		"its entries, as hash/c:bytes:%s", fmt.Sprintf(format, args...), h.name, missTestSeed, h.l, h.begun, cutShow(h.root), b.String())
}

// move makes a tree the stored one. It also compares the reference with the second builder.
func (h *missTestDir) move(entries []Entry, root Root, blocks map[block.Ref][]byte, list []fakeBlock) {
	h.t.Helper()
	h.stored, h.root, h.list, h.steps = entries, root, list, nil
	h.was = missTestShapeOfEntries(h.l, entries)
	h.places = make(map[block.Ref]fakeBlock)
	for _, b := range list {
		h.places[b.ref] = b
	}
	maps.Copy(h.content, blocks)
	if len(entries) == 0 || len(list) == 0 {
		return
	}
	for range 4 {
		r := missTestAround(entries[h.r.IntN(len(entries))].Cookie>>7, uint8(h.r.IntN(57)))
		for level := range min(int(root.Depth)+1, MaxDepth) {
			meet := int64(0)
			for _, b := range list {
				if b.level == level && missTestMeet(b.r, r) {
					meet++
				}
			}
			if n := h.was.blocks(level, r); n != meet {
				h.fail("the test is wrong: its reference counts %d blocks of level %d in %+v, and the second builder %d", n, level, r, meet)
			}
		}
	}
}

func (h *missTestDir) fetch(r block.Ref) []byte {
	if _, ok := h.places[r]; !ok {
		return nil
	}
	return h.content[r]
}

// at is the Ref of the stored block of a level with exactly this range.
func (h *missTestDir) at(level int, r Range) block.Ref {
	h.t.Helper()
	for _, b := range h.list {
		if b.level == level && b.r == r {
			return b.ref
		}
	}
	h.fail("the case has no block of level %d with %+v", level, r)
	return block.Ref{}
}

// sum is what the changes of both sets add to r.
func (h *missTestDir) sum(r Range) Sums {
	size, count, splits := h.is.sum(r)
	size0, count0, splits0 := h.was.sum(r)
	out := Sums{Bytes: size - size0, Count: count - count0}
	if h.own {
		splits, splits0 = h.live.net.sum(r), [MaxDepth]int64{}
		for level, n := range h.sealed.net.sum(r) {
			splits[level] += n
		}
	}
	for level := range out.Splits {
		out.Splits[level] = splits[level] - splits0[level]
	}
	return out
}

// needed is each stored block that a step needs by ADR 0068 §13, What it needs. is is the
// directory after the step.
func (h *missTestDir) needed(is *missTestShape, step []Change) map[block.Ref]bool {
	need := make(map[block.Ref]bool)
	for level := range int(h.root.Depth) + 1 {
		for _, c := range step {
			r := is.longest(level, c.Cookie>>7)
			for _, b := range h.list {
				if b.level == level && missTestMeet(b.r, r) {
					need[b.ref] = true
				}
			}
		}
	}
	return need
}

// ordered checks that each call names the higher levels first, and each level ascending.
func (h *missTestDir) ordered(rounds [][]block.Ref) {
	h.t.Helper()
	for call, need := range rounds {
		for i := 1; i < len(need); i++ {
			a, b := h.places[need[i-1]], h.places[need[i]]
			if a.level < b.level || a.level == b.level && a.r.Start >= b.r.Start {
				h.fail("call %d names %s, want the higher levels first, and each level ascending", call, h.text(need))
			}
		}
	}
}

// step gets the old blocks for a step, and only after that it changes the directory. If the
// tree would be too deep, the step fails and nothing changes.
func (h *missTestDir) step(step []Change) missTestRun {
	h.t.Helper()
	h.steps = append(h.steps, step)
	next := cutApply(h.now, step)
	is := missTestShapeOfEntries(h.l, next)
	sets := h.sum
	if slices.Equal(h.stored, h.now) && h.r.IntN(2) == 0 {
		sets = nil
	}
	run := missTestLoop(h.looks, h.root, sets, step, h.held, h.fetch)
	if run.wrong != "" {
		h.fail("at the last step: %s", run.wrong)
	}
	if len(run.absent) > 0 {
		h.fail("at the last step Missing names %v, which are not in the stored tree", run.absent)
	}
	h.ordered(run.rounds)
	if len(h.list) == 0 && len(run.asked) > 0 {
		h.fail("at the last step Missing asks held for a block, and the stored directory has none")
	}

	need := h.needed(is, step)
	if is.deep() {
		if !errors.Is(run.err, ErrTooDeep) {
			h.fail("at the last step Missing = %v, want ErrTooDeep", run.err)
		}
		for r := range need {
			if h.held[r] == nil {
				h.fail("at the last step ErrTooDeep comes while %s is missing", h.text([]block.Ref{r}))
			}
		}
		// The call has failed, so it lets go of what it fetched.
		for _, r := range run.named() {
			delete(h.held, r)
		}
		h.steps = h.steps[:len(h.steps)-1]
		return run
	}
	if run.err != nil {
		h.fail("at the last step Missing = %v, want nil", run.err)
	}
	for r := range need {
		if !run.asked[r] {
			h.fail("at the last step Missing does not ask held for %s, which is needed", h.text([]block.Ref{r}))
		}
	}
	if want := missTestExpect(h.is, is, step); !slices.Equal(run.splits, want) {
		h.fail("at the last step the Splits are %x, want %x", run.splits, want)
	}
	if !h.live.net.take(step, run.splits) {
		h.fail("after the last step a range has a net that is not -1, 0 or 1: %v", h.live.net)
	}

	for _, c := range step {
		h.live.cookies[c.Cookie] = true
		if c.Old != (Entry{}) && c.New == (Entry{}) {
			h.removed = append(h.removed, c.Old)
		}
		if c.Old == (Entry{}) && c.New != (Entry{}) && slices.ContainsFunc(h.grown, func(g [2]Range) bool {
			return cutHolds(g[1], c.Cookie>>7) && !cutHolds(g[0], c.Cookie>>7)
		}) {
			h.seen[missTestCameBack]++
		}
	}
	maps.Copy(h.live.asked, run.asked)
	h.now, h.is = next, is
	h.nets()
	return run
}

// nets compares the total of the Splits that the caller kept with the reference, in Ω and in
// random ranges.
func (h *missTestDir) nets() {
	h.t.Helper()
	ranges := []Range{Whole()}
	for range 3 {
		hash := h.r.Uint64N(1 << 56)
		if n := len(h.removed); n > 0 && h.r.IntN(2) == 0 {
			hash = h.removed[h.r.IntN(n)].Cookie >> 7
		} else if n := len(h.now); n > 0 {
			hash = h.now[h.r.IntN(n)].Cookie >> 7
		}
		ranges = append(ranges, missTestAround(hash, uint8(h.r.IntN(57))))
	}
	for _, r := range ranges {
		_, _, is := h.is.sum(r)
		_, _, was := h.was.sum(r)
		sealed, live := h.sealed.net.sum(r), h.live.net.sum(r)
		for level := range is {
			if got, want := sealed[level]+live[level], is[level]-was[level]; got != want {
				h.fail("in %+v the kept Splits of level %d add up to %d, want %d", r, level, got, want)
			}
		}
	}
}

// seal makes the steps so far the sealed set. Its point runs until finish.
func (h *missTestDir) seal() {
	h.sealed, h.live = h.live, missTestNewSet()
	h.begun, h.atSeal = true, h.now
}

// finish does the point of the sealed set with the blocks alone for which its steps asked. If
// ok is false, the point fails after that, and the live set gets the changes back. Else the
// new root is the stored one.
func (h *missTestDir) finish(ok bool) {
	h.t.Helper()
	ctx := context.Background()
	changes := cutDiff(h.stored, h.atSeal)
	root, blocks := h.root, map[block.Ref][]byte(nil)
	if len(changes) > 0 {
		root, blocks = build(h.atSeal, h.l)
		held := make(map[block.Ref][]byte)
		for r := range h.sealed.asked {
			if b := h.held[r]; b != nil {
				held[r] = b.p
			}
		}
		h.store.give(held)
		got, list, err := h.points.Splice(ctx, h.root, changes)
		if lacks := h.store.lacked(); len(lacks) > 0 {
			h.fail("at the point Splice fetches %s, and that is not held", h.text(lacks))
		}
		if err != nil || got != root {
			h.fail("at the point Splice gives %v and the root %s, want nil and %s", err, cutShow(got), cutShow(root))
		}
		err = h.points.Check(ctx, h.root, changes, got, list)
		if lacks := h.store.lacked(); len(lacks) > 0 {
			h.fail("at the point Check fetches %s, and that is not held", h.text(lacks))
		}
		if err != nil {
			h.fail("at the point Check = %v, want nil", err)
		}
	}
	for r, b := range h.held {
		if !bytes.Equal(b.p, h.content[r]) {
			h.fail("the held bytes of %s have changed", h.text([]block.Ref{r}))
		}
	}

	if !ok {
		if !h.live.net.join(h.sealed.net) {
			h.fail("after the giving back a range has a net that is not -1, 0 or 1: %v", h.live.net)
		}
		maps.Copy(h.live.asked, h.sealed.asked)
		maps.Copy(h.live.cookies, h.sealed.cookies)
		h.sealed, h.begun = missTestNewSet(), false
		h.nets()
		return
	}

	kept := make(map[block.Ref]*missTestBlock)
	for r, b := range h.held {
		if h.sealed.asked[r] || h.live.asked[r] {
			kept[r] = b
		}
	}
	h.grown = nil
	if len(changes) > 0 {
		list := blocksOf(h.t, root, blocks, h.l)
		h.count(changes, root, list)
		before := h.places
		h.move(h.atSeal, root, blocks, list)
		for _, b := range list {
			old, there := before[b.ref]
			if !there {
				kept[b.ref] = &missTestBlock{p: bytes.Clone(blocks[b.ref])}
			} else if old.r != b.r {
				h.grown = append(h.grown, [2]Range{old.r, b.r})
			}
		}
	}
	h.sealed, h.begun = missTestNewSet(), false
	h.nets()
	if len(h.live.cookies) > 0 {
		if slices.ContainsFunc(h.now, func(e Entry) bool {
			return h.live.cookies[e.Cookie] && slices.ContainsFunc(h.grown, func(g [2]Range) bool {
				return cutHolds(g[1], e.Cookie>>7) && !cutHolds(g[0], e.Cookie>>7)
			})
		}) {
			h.seen[missTestDuring]++
		}
		h.held = kept
		h.letGo()
		return
	}
	h.live = missTestNewSet()
	if !h.rich {
		h.held = make(map[block.Ref]*missTestBlock)
		return
	}
	maps.Copy(h.held, kept)
	h.others()
}

// others makes some stored blocks held for which no step asked.
func (h *missTestDir) others() {
	for _, b := range h.list {
		if h.held[b.ref] == nil && h.r.IntN(2) == 0 {
			h.held[b.ref] = &missTestBlock{p: bytes.Clone(h.content[b.ref])}
		}
	}
}

// letGo asks on the new root what the live set needs there, by a change whose Old is its New
// at each place (ADR 0068 §13). All of it must be held (§3, After a stored point). The rest
// goes.
func (h *missTestDir) letGo() {
	h.t.Helper()
	there := make(map[uint64]Entry)
	for _, e := range h.now {
		there[e.Cookie] = e
	}
	var step []Change
	for _, cookie := range slices.Sorted(maps.Keys(h.live.cookies)) {
		step = append(step, Change{Cookie: cookie, Old: there[cookie], New: there[cookie]})
	}
	h.live.asked = make(map[block.Ref]bool)
	if run := h.step(step); len(run.rounds) > 0 {
		h.fail("on the new root the live set needs %s, and the sets and the point do not have it", h.text(run.named()))
	}
	maps.DeleteFunc(h.held, func(r block.Ref, _ *missTestBlock) bool { return !h.live.asked[r] })
}

// point does a point that succeeds, with all steps so far.
func (h *missTestDir) point() {
	h.t.Helper()
	h.seal()
	h.finish(true)
}

// count counts the cases of missTestCases that a point has.
func (h *missTestDir) count(changes []Change, root Root, list []fakeBlock) {
	gone, leaves := 0, make(map[block.Ref]bool)
	for _, c := range changes {
		if c.New != (Entry{}) {
			continue
		}
		gone++
		for _, b := range h.list {
			if b.level == 0 && cutHolds(b.r, c.Cookie>>7) {
				leaves[b.ref] = true
			}
		}
	}
	// The blocks of the new tree that hold what two or more old ones of their level held.
	inside := func(a, b Range) bool { return a.Bits <= b.Bits && cutHolds(b, a.Start) }
	var joined []fakeBlock
	for _, b := range list {
		n := 0
		for _, o := range h.list {
			if o.level == b.level && inside(o.r, b.r) {
				n++
			}
		}
		if n > 1 {
			joined = append(joined, b)
		}
	}
	up := slices.ContainsFunc(joined, func(b fakeBlock) bool {
		return slices.ContainsFunc(joined, func(c fakeBlock) bool { return c.level == b.level-1 && inside(c.r, b.r) })
	})
	hadBlocks, none := h.root.Name != (seal.Name{}), root.Name == (seal.Name{})
	for name, met := range map[string]bool{
		missTestMany:      gone >= 5 && len(leaves) >= 2,
		missTestTwoLevels: up,
		missTestOneChild: slices.ContainsFunc(h.list, func(b fakeBlock) bool {
			return b.level > 0 && cutRow(b, root, list, changes) == cutNodeOnly
		}),
		missTestRecord: hadBlocks && none && root.Count > 0,
		missTestEmpty:  hadBlocks && none && root.Count == 0,
	} {
		if met {
			h.seen[name]++
		}
	}
}

// names does a step whose calls must name exactly these blocks.
func (h *missTestDir) names(step []Change, want ...block.Ref) {
	h.t.Helper()
	got := h.step(step).named()
	extra := slices.ContainsFunc(got, func(r block.Ref) bool { return !slices.Contains(want, r) })
	if extra || len(got) != len(want) {
		h.fail("the last step names %s, want %s", h.text(got), h.text(want))
	}
}

// missTestSpec is an entry without a name.
type missTestSpec struct {
	cookie uint64
	size   int
}

// missTestSize is a random size of which a whole group fits in one leaf.
func missTestSize(r *rand.Rand, l limits) int {
	if l == realLimits() {
		return 19 + r.IntN(255)
	}
	return 10 * (2 + r.IntN(l.leaf/l.group/10-1))
}

// missTestFree draws a cookie in the range that is not used, often at one of its ends.
func missTestFree(r *rand.Rand, l limits, in Range, used map[uint64]bool) (uint64, bool) {
	for range 12 {
		hash := in.Start
		switch r.IntN(5) {
		case 0:
		case 1:
			hash += uint64(1)<<in.Bits - 1
		default:
			hash += r.Uint64N(uint64(1) << in.Bits)
		}
		cookie := hash<<7 | uint64(r.IntN(l.group))
		if hash > 0 && !used[cookie] {
			used[cookie] = true
			return cookie, true
		}
	}
	return 0, false
}

// missTestParts are sizes of 20 to 100 that make total, which is a multiple of 10 and at
// least 20.
func missTestParts(r *rand.Rand, total int) []int {
	var parts []int
	for total > 0 {
		size := []int{20, 30, 50, 60, 90, 100}[r.IntN(6)]
		if rest := total - size; rest == 0 || rest >= 20 {
			parts = append(parts, size)
			total = rest
		}
	}
	return parts
}

// missTestScatter is up to most entries, of which about half are in one narrow range.
func missTestScatter(r *rand.Rand, l limits, most int) []missTestSpec {
	used := make(map[uint64]bool)
	narrow := missTestAround(r.Uint64N(1<<56), uint8(2+r.IntN(54)))
	var specs []missTestSpec
	for range most/2 + r.IntN(most/2+1) {
		in := Whole()
		if r.IntN(2) == 0 {
			in = narrow
		}
		if cookie, ok := missTestFree(r, l, in, used); ok {
			specs = append(specs, missTestSpec{cookie, missTestSize(r, l)})
		}
	}
	return specs
}

// missTestTight is entries that are made by halves, with leaves that are exactly full or have
// one name more, and with about as many of them as nodes can have. Its sizes are for a
// leaf/group of 100.
func missTestTight(r *rand.Rand, l limits) []missTestSpec {
	used := make(map[uint64]bool)
	var specs []missTestSpec
	put := func(in Range, sizes ...int) {
		for _, size := range sizes {
			if cookie, ok := missTestFree(r, l, in, used); ok {
				specs = append(specs, missTestSpec{cookie, size})
			}
		}
	}
	var cells func(in Range, n int)
	cells = func(in Range, n int) {
		if n <= 1 || in.Bits == 0 {
			put(in, missTestParts(r, l.leaf)...)
			return
		}
		low, high := tripHalves(in)
		first := 1 + r.IntN(n-1)
		cells(low, first)
		cells(high, n-first)
	}
	var fill func(in Range, deeper int)
	fill = func(in Range, deeper int) {
		switch n := r.IntN(20); {
		case n < 3:
			// An empty range.
		case n < 6 || in.Bits == 0:
			put(in, missTestSize(r, l))
		case n < 9:
			put(in, missTestParts(r, l.leaf)...)
		case n < 11:
			put(in, missTestParts(r, l.leaf+20)...)
		case n < 13:
			cells(in, []int{l.node, l.node + 1, l.node * l.node, l.node*l.node + 1}[r.IntN(4)])
		case deeper == 0:
			put(in, missTestSize(r, l), missTestSize(r, l))
		default:
			low, high := tripHalves(in)
			fill(low, deeper-1)
			fill(high, deeper-1)
		}
	}
	in := Whole()
	if r.IntN(4) == 0 {
		in = missTestAround(r.Uint64N(1<<56), uint8(3+r.IntN(20)))
	}
	low, high := tripHalves(in)
	deeper := 1 + r.IntN(4)
	fill(low, deeper)
	fill(high, deeper)
	return specs
}

// missTestStart is the entries of a random directory that is not too deep. A tight one has
// nodes.
func missTestStart(r *rand.Rand, l limits, m *cutMaker, tight bool, most int) []Entry {
	for range 300 {
		var specs []missTestSpec
		if tight {
			specs = missTestTight(r, l)
		} else {
			specs = missTestScatter(r, l, most)
		}
		slices.SortFunc(specs, func(a, b missTestSpec) int { return cmp.Compare(a.cookie, b.cookie) })
		s := missTestShapeOf(l, len(specs), func(i int) (uint64, int) { return specs[i].cookie >> 7, specs[i].size })
		if s.deep() || tight && s.sizes[len(specs)] <= uint64(l.leaf) {
			continue
		}
		var entries []Entry
		for _, spec := range specs {
			entries = append(entries, m.entry(spec.cookie>>7, spec.cookie&127, spec.size))
		}
		return entries
	}
	return nil
}

// adds is up to n names that come. Some were there before, and many come near a place that a
// change has emptied.
func (h *missTestDir) adds(n int) []Change {
	r := h.r
	used := make(map[uint64]bool)
	for _, e := range h.now {
		used[e.Cookie] = true
	}
	var changes []Change
	for range n {
		if len(h.removed) > 0 && r.IntN(4) == 0 {
			if e := h.removed[r.IntN(len(h.removed))]; !used[e.Cookie] {
				used[e.Cookie] = true
				changes = append(changes, cutAdd(e)...)
				continue
			}
		}
		in := Whole()
		switch kind := r.IntN(4); {
		case kind == 0 && len(h.removed) > 0:
			in = missTestAround(h.removed[r.IntN(len(h.removed))].Cookie>>7, uint8(r.IntN(50)))
		case kind == 1 && len(h.now) > 0:
			in = missTestAround(h.now[r.IntN(len(h.now))].Cookie>>7, uint8(r.IntN(57)))
		case kind == 2 && len(h.grown) > 0:
			in = h.grown[r.IntN(len(h.grown))][1]
		}
		if cookie, ok := missTestFree(r, h.l, in, used); ok {
			changes = append(changes, cutAdd(h.m.entry(cookie>>7, cookie&127, missTestSize(r, h.l)))...)
		}
	}
	return cutBatch(changes)
}

// draw is a random step, or nothing. With shrink it is mostly one that makes the directory
// smaller. big is the most names that come at once.
func (h *missTestDir) draw(shrink bool, big int) []Change {
	r := h.r
	if len(h.now) == 0 {
		return h.adds(1 + r.IntN(big))
	}
	one := h.now[r.IntN(len(h.now))]
	other := func(size int) []Change {
		return cutSwap(one, h.m.entry(one.Cookie>>7, one.Cookie&127, size))
	}
	kind := r.IntN(20)
	if shrink && r.IntN(4) > 0 {
		kind = r.IntN(9)
	}
	switch kind {
	case 0, 1, 2, 3:
		return cutGone(one)
	case 4, 5:
		// All names of a range, or all but one.
		from, to := h.is.in(missTestAround(one.Cookie>>7, uint8(r.IntN(57))))
		names := slices.Clone(h.now[from:to])
		if len(names) > 1 && r.IntN(2) == 0 {
			i := r.IntN(len(names))
			names = slices.Delete(names, i, i+1)
		}
		return cutGone(names...)
	case 6:
		// All names around a stored block but its own.
		if len(h.list) == 0 {
			return cutGone(one)
		}
		b := h.list[r.IntN(len(h.list))]
		from, to := h.is.in(missTestAround(b.r.Start, b.r.Bits+uint8(r.IntN(57-int(b.r.Bits)))))
		names := slices.DeleteFunc(slices.Clone(h.now[from:to]), func(e Entry) bool { return cutHolds(b.r, e.Cookie>>7) })
		return cutGone(names...)
	case 7:
		// All names but a few.
		if r.IntN(3) > 0 {
			return cutGone(one)
		}
		names := slices.Clone(h.now)
		for range min(r.IntN(4), len(names)) {
			i := r.IntN(len(names))
			names = slices.Delete(names, i, i+1)
		}
		return cutGone(names...)
	case 8, 9:
		return other(10 * (2 + r.IntN(max(1, one.Size()/10-1))))
	case 10:
		return other(missTestSize(r, h.l))
	case 11:
		return cutSwap(one, cutNumber(one))
	case 12, 13, 14:
		return h.adds(1 + r.IntN(big))
	case 15, 16:
		// A rename.
		return cutBatch(cutGone(one), h.adds(1))
	case 17:
		return cutSwap(one, one)
	}
	return cutBatch(cutGone(one), h.adds(1+r.IntN(big)))
}

// some does up to n random steps, and at least one try.
func (h *missTestDir) some(n int, shrink bool, big int) {
	h.t.Helper()
	for range 1 + h.r.IntN(n) {
		if step := h.draw(shrink, big); len(step) > 0 {
			h.step(step)
		}
	}
}

// TestMissingHeldIsEnough covers ADR 0068 §3 and §14, test 2, for one directory: the blocks
// that Missing named at the steps are all that Splice and Check fetch at the point.
func TestMissingHeldIsEnough(t *testing.T) {
	seen := make(map[string]int)
	for i, l := range []limits{{200, 2, 2}, {200, 3, 2}, {300, 4, 3}, {200, 5, 2}, realLimits()} {
		t.Run(fmt.Sprintf("%+v", l), func(t *testing.T) {
			histories, most, big := missTestSmallHistories, 8*l.node, 4
			if l == realLimits() {
				histories, most, big = missTestRealHistories, 2500, 100
			}
			for n := range histories {
				id := uint64(10000*(i+1) + n)
				r := rand.New(rand.NewPCG(missTestSeed, id))
				m := cutNewMaker()
				var start []Entry
				if n%8 != 7 {
					start = missTestStart(r, l, m, n%2 == 0 && l != realLimits(), most)
				}
				h := missTestOpen(t, fmt.Sprintf("stream %d", id), r, m, l, start, seen)
				h.rich = n%4 >= 2
				if h.rich {
					h.others()
				}
				for range missTestPoints {
					h.some(4, false, big)
					h.point()
				}
			}
		})
	}
	t.Logf("seed %d, the cases: %v", missTestSeed, seen)
	for _, name := range missTestCases {
		if seen[name] == 0 {
			t.Errorf("no point had this case: %s (ADR 0068 §14, test 2)", name)
		}
	}
}

// TestMissingAtTheLimits covers ADR 0068 §3 and §14, test 2, as TestMissingHeldIsEnough does,
// for directories whose leaves and nodes are exactly full, or have one name or one child too
// many. There a count that is wrong by one leaves a block out.
func TestMissingAtTheLimits(t *testing.T) {
	for i, l := range []limits{{200, 2, 2}, {200, 3, 2}, {200, 4, 2}, {300, 3, 3}, {300, 2, 3}} {
		t.Run(fmt.Sprintf("%+v", l), func(t *testing.T) {
			depths := make(map[uint32]int)
			for n := range missTestLimitHistories {
				id := uint64(100000*(i+1) + n)
				r := rand.New(rand.NewPCG(missTestSeed, id))
				m := cutNewMaker()
				h := missTestOpen(t, fmt.Sprintf("stream %d", id), r, m, l, missTestStart(r, l, m, true, 0), make(map[string]int))
				depths[h.root.Depth]++
				if r.IntN(2) == 0 {
					h.rich = true
					h.others()
				}
				h.some(4, true, 1)
				h.point()
			}
			for depth := uint32(1); depth <= MaxDepth; depth++ {
				if depths[depth] == 0 {
					t.Errorf("no directory has the depth %d, so the test shows too little: %v", depth, depths)
				}
			}
		})
	}
}

// TestMissingTwoSets covers ADR 0068 §3, Why the blocks are enough, and §13, The caller keeps
// a Splits by range. Steps come while the point of a sealed set runs. If the point fails, the
// live set gets all back. If it is stored, the live set stands on the new root, and all that
// it needs there is held. The kept Splits are right after each of these.
func TestMissingTwoSets(t *testing.T) {
	failed, stored := 0, 0
	seen := make(map[string]int)
	for i, l := range []limits{{200, 2, 2}, {200, 3, 2}, {300, 3, 3}} {
		t.Run(fmt.Sprintf("%+v", l), func(t *testing.T) {
			for n := range missTestSetHistories {
				id := uint64(1000000*(i+1) + n)
				r := rand.New(rand.NewPCG(missTestSeed, id))
				m := cutNewMaker()
				h := missTestOpen(t, fmt.Sprintf("stream %d", id), r, m, l, missTestStart(r, l, m, n%4 > 0, 8*l.node), seen)
				h.own = n%2 == 1
				for range missTestSeals {
					h.some(3, true, 2)
					h.seal()
					h.some(3, n%3 == 0, 2)
					ok := r.IntN(3) > 0
					if ok {
						stored++
					} else {
						failed++
					}
					h.finish(ok)
				}
				h.some(2, false, 2)
				h.point()
			}
		})
	}
	if failed == 0 || stored == 0 {
		t.Errorf("%d points failed and %d were stored, so the test shows too little", failed, stored)
	}
	t.Logf("seed %d: %d points have the case: %s", missTestSeed, seen[missTestDuring], missTestDuring)
	if seen[missTestDuring] == 0 {
		t.Errorf("no point had this case: %s (ADR 0068 §3, the sixth row, and §14, test 2)", missTestDuring)
	}
}

// TestMissingCameAndWent covers ADR 0068 §13, The sums are exact: a name that came and went
// leaves nothing behind. The leaf with places 0 to 3 is full, and a name at place 1 splits
// only the range of places 0 and 1.
func TestMissingCameAndWent(t *testing.T) {
	m := cutNewMaker()
	h := missTestHand(t, "a name comes and goes", m, limits{100, 4, 2}, m.pairs(0, 4, 8)...)
	e := m.entry(cutAt(1), 0, 30)
	h.step(cutAdd(e))
	if want := map[Range]int{cutPart(3, 0): 1}; !maps.Equal(h.live.net[0], want) || len(h.live.net[1]) != 0 {
		t.Errorf("with the name the kept Splits are %v, want only %v at level 0 (ADR 0068 §13)", h.live.net, want)
	}
	h.step(cutGone(e))
	for level, net := range h.live.net {
		if len(net) != 0 {
			t.Errorf("without the name the kept Splits of level %d are %v, want none (ADR 0068 §13)", level, net)
		}
	}
	if got := h.sum(Whole()); got != (Sums{}) {
		t.Errorf("without the name the sums are %+v, want zero (ADR 0068 §13)", got)
	}
}

// missTestThree is A with 90 bytes, B with 90, C with 20, and D with 100 in the upper half. A
// leaf holds 100. A and B come together after both lost 50 bytes, and then C fits too.
func missTestThree(t *testing.T, name string) (h *missTestDir, a, b, c, d []Entry) {
	t.Helper()
	m := cutNewMaker()
	a = []Entry{m.entry(cutAt(0), 0, 50), m.entry(cutAt(1), 0, 40)}
	b = []Entry{m.entry(cutAt(2), 0, 50), m.entry(cutAt(3), 0, 40)}
	c = []Entry{m.entry(cutAt(4), 0, 20)}
	d = m.pairs(8)
	return missTestHand(t, name, m, limits{100, 4, 2}, slices.Concat(a, b, c, d)...), a, b, c, d
}

// TestMissingByHand covers ADR 0068 §13, What it needs, with the blocks that each step names.
func TestMissingByHand(t *testing.T) {
	t.Run("two removals make a range fit", func(t *testing.T) {
		h, a, b, _, _ := missTestThree(t, "two steps")
		h.names(cutGone(a[0]), h.at(1, Whole()), h.at(0, cutPart(3, 0)))
		h.names(cutGone(b[0]), h.at(0, cutPart(3, 1)), h.at(0, cutPart(2, 1)))
		h.point()

		h, a, b, _, _ = missTestThree(t, "one step")
		h.names(cutGone(a[0], b[0]), h.at(1, Whole()), h.at(0, cutPart(3, 0)), h.at(0, cutPart(3, 1)), h.at(0, cutPart(2, 1)))
		h.point()
	})
	t.Run("a name comes into a full leaf", func(t *testing.T) {
		m := cutNewMaker()
		h := missTestHand(t, "a full leaf", m, limits{100, 4, 2}, m.pairs(0, 4, 8)...)
		h.names(cutAdd(m.entry(cutAt(1), 0, 30)), h.at(1, Whole()), h.at(0, cutPart(2, 0)))
		h.point()
	})
	t.Run("a removal beside a full neighbour", func(t *testing.T) {
		m := cutNewMaker()
		entries := m.pairs(0, 4, 8)
		h := missTestHand(t, "a full neighbour", m, limits{100, 4, 2}, entries...)
		h.names(cutGone(entries[0]), h.at(1, Whole()), h.at(0, cutPart(2, 0)))
		h.point()
	})
	t.Run("a join of two nodes", func(t *testing.T) {
		// A node holds 3. In the lower half are two nodes with two leaves each. After both
		// removals it has 3 leaves, and the first one grows over the place.
		m := cutNewMaker()
		one, two := m.entry(cutAt(2), 0, 50), m.entry(cutAt(3), 0, 30)
		h := missTestHand(t, "two nodes", m, limits{100, 3, 2}, append(m.pairs(0, 4, 6, 8, 12), one, two)...)
		h.names(cutGone(one), h.at(2, Whole()), h.at(1, cutPart(2, 0)), h.at(0, cutPart(3, 1)))
		h.names(cutGone(two), h.at(1, cutPart(2, 1)), h.at(0, cutPart(3, 0)))
		h.point()
	})
	t.Run("a join of two leaves makes two nodes join", func(t *testing.T) {
		// A node holds 3. The lower half has two nodes: one with leaves of 60 and 60 bytes, and
		// one with two full leaves. After the removal the first two leaves have 90 bytes and
		// join. So the lower half has 3 leaves in place of 4, and its nodes join too.
		m := cutNewMaker()
		gone := m.entry(cutAt(0), 0, 30)
		small := []Entry{gone, m.entry(cutAt(0), 1, 30), m.entry(cutAt(2), 0, 30), m.entry(cutAt(2), 1, 30)}
		h := missTestHand(t, "a join above a join", m, limits{100, 3, 2}, append(m.pairs(4, 6, 8, 12), small...)...)
		h.names(cutGone(gone), h.at(2, Whole()), h.at(1, cutPart(2, 0)), h.at(1, cutPart(2, 1)), h.at(0, cutPart(3, 0)), h.at(0, cutPart(3, 1)))
		h.point()
		if h.seen[missTestTwoLevels] != 1 {
			t.Errorf("the point does not count as %q, so the case shows nothing (ADR 0068 §14, test 2)", missTestTwoLevels)
		}
	})
	t.Run("each round", func(t *testing.T) {
		// A node holds 3. The leaves are those of the places 0, 8, 12, 13 and 14, and the nodes
		// of level 1 have 1, 1 and 3 of them. After the step two leaves are left, so all fits in
		// one node. That shows only when the node with 3 leaves is held: its split ranges go.
		m := cutNewMaker()
		entries := m.pairs(0, 8, 12, 13, 14)
		h := missTestHand(t, "each round", m, limits{100, 3, 2}, entries...)
		want := [][]block.Ref{
			{h.at(2, Whole())},
			{h.at(1, cutPart(2, 2)), h.at(1, cutPart(2, 3))},
			{h.at(1, cutPart(1, 0)), h.at(0, cutPart(2, 2)), h.at(0, cutPart(4, 12)), h.at(0, cutPart(4, 13)), h.at(0, cutPart(3, 7))},
		}
		run := h.step(cutGone(entries[4:]...))
		if !missTestSameRounds(run.rounds, want) {
			var got []string
			for _, need := range run.rounds {
				got = append(got, h.text(need))
			}
			t.Errorf("the calls name %q, want the top node, then two nodes, and then the node with one child and 4 leaves (ADR 0068 §13)", got)
		}
		h.point()
	})
	t.Run("a directory goes back into its record", func(t *testing.T) {
		m := cutNewMaker()
		all := m.pairs(0, 4, 8)
		h := missTestHand(t, "the record", m, limits{100, 4, 2}, all...)
		h.names(cutGone(all[1:]...), h.at(1, Whole()), h.at(0, cutPart(2, 0)), h.at(0, cutPart(2, 1)), h.at(0, cutPart(1, 1)))
		h.point()
		if h.root.Name != (seal.Name{}) || h.root.Count != 1 {
			t.Errorf("the case has the root %s, want one name in the record", cutShow(h.root))
		}
		// There are no blocks now.
		h.names(cutAdd(all[1]))
		h.names(cutGone(all[0], all[1]))
		h.point()
		h.names(cutAdd(all...))
		h.point()
	})
}

// TestMissingEmptiedHalf covers ADR 0068 §3, the sixth row. A has one name of 90 bytes in the
// lower part, and B has 150 bytes in the upper part. The removal of the name empties a half,
// and then a name comes back into it. A leaf holds 200.
func TestMissingEmptiedHalf(t *testing.T) {
	for _, tc := range []struct {
		name string

		// b and more are the places of B, and of a full leaf if it is not 0.
		b    uint64
		more uint64

		rangeA, rangeB Range
	}{
		{"the halves of all hashes", 8, 0, cutPart(1, 0), cutPart(1, 1)},
		{"the halves of the lower half", 4, 8, cutPart(2, 0), cutPart(2, 1)},
	} {
		open := func(t *testing.T) (h *missTestDir, gone, back Entry, a, b block.Ref) {
			t.Helper()
			m := cutNewMaker()
			gone, back = m.entry(cutAt(0), 0, 90), m.entry(cutAt(1), 0, 90)
			entries := []Entry{gone, m.entry(cutAt(tc.b), 0, 80), m.entry(cutAt(tc.b), 1, 70)}
			if tc.more > 0 {
				entries = append(entries, m.entry(cutAt(tc.more), 0, 100), m.entry(cutAt(tc.more), 1, 100))
			}
			h = missTestHand(t, tc.name, m, limits{200, 4, 2}, entries...)
			a, b = h.at(0, tc.rangeA), h.at(0, tc.rangeB)
			h.names(cutGone(gone), h.at(1, Whole()), a, b)
			return h, gone, back, a, b
		}
		t.Run(tc.name+", before the point", func(t *testing.T) {
			h, _, back, _, _ := open(t)
			h.names(cutAdd(back))
			h.point()
		})
		t.Run(tc.name+", after the point", func(t *testing.T) {
			h, _, back, _, b := open(t)
			held := h.held
			h.point()
			if _, ok := h.places[b]; !ok {
				t.Fatalf("the new tree does not have B, so the case shows nothing (ADR 0066 §11)")
			}
			// B was held for the last point, and stays held.
			h.held = map[block.Ref]*missTestBlock{b: held[b]}
			if tc.more > 0 {
				h.names(cutAdd(back), h.at(1, Whole()))
			} else {
				h.names(cutAdd(back))
			}
			h.point()
		})
		t.Run(tc.name+", during the point", func(t *testing.T) {
			h, _, back, _, b := open(t)
			h.seal()
			h.names(cutAdd(back))
			h.finish(true)
			// finish has asked on the new root what the live set needs, and let go of the rest.
			if _, ok := h.places[b]; !ok {
				t.Fatalf("the new tree does not have B, so the case shows nothing (ADR 0066 §11)")
			}
			if !h.live.asked[b] || h.held[b] == nil {
				t.Errorf("on the new root the live set asks for B: %v, and holds it: %v, want true and true (ADR 0068 §3)", h.live.asked[b],
					h.held[b] != nil)
			}
			if h.seen[missTestDuring] != 1 {
				t.Errorf("the point does not count as %q (ADR 0068 §14, test 2)", missTestDuring)
			}
			h.point()
		})
	}
}

// TestMissingNothingChanges covers ADR 0068 §13, A Change whose Old equals its New: it is
// valid, its Splits are zero, and Missing names what the changes of the sets need there.
func TestMissingNothingChanges(t *testing.T) {
	h, a, b, c, d := missTestThree(t, "Old is New")
	h.step(cutGone(a[0]))
	h.step(cutGone(b[0]))
	top, lower := h.at(1, Whole()), []block.Ref{h.at(0, cutPart(3, 0)), h.at(0, cutPart(3, 1)), h.at(0, cutPart(2, 1))}
	none := func(place uint64) []Change { return []Change{{Cookie: cutAt(place) << 7}} }
	for _, tc := range []struct {
		name string
		step []Change
		want []block.Ref
	}{
		{"a name where three leaves are joined", cutSwap(c[0], c[0]), append([]block.Ref{top}, lower...)},
		{"no name where three leaves are joined", none(5), append([]block.Ref{top}, lower...)},
		{"the place of a name that went", []Change{{Cookie: a[0].Cookie}}, append([]block.Ref{top}, lower...)},
		{"a name in the full leaf", cutSwap(d[0], d[0]), []block.Ref{top, h.at(0, cutPart(1, 1))}},
		{"no name beside the full leaf", none(12), []block.Ref{top, h.at(0, cutPart(1, 1))}},
	} {
		h.name = tc.name
		h.held = make(map[block.Ref]*missTestBlock)
		run := h.step(tc.step)
		if got := run.named(); !slices.Equal(got, tc.want) {
			t.Errorf("%s: Missing names %s, want %s (ADR 0068 §13)", tc.name, h.text(got), h.text(tc.want))
		}
		if !slices.Equal(run.splits, make([]Splits, 1)) {
			t.Errorf("%s: the Splits are %x, want one that is zero (ADR 0068 §13)", tc.name, run.splits)
		}
	}
}

// TestMissingDoesNotCompareOld covers ADR 0068 §13: Missing never gives ErrConflict.
func TestMissingDoesNotCompareOld(t *testing.T) {
	m := cutNewMaker()
	small := m.entry(cutAt(12), 0, 30)
	entries := append(m.pairs(0, 4, 8), small)
	h := missTestHand(t, "a wrong Old", m, limits{100, 4, 2}, entries...)
	wrong := cutNumber(entries[0])
	far := m.entry(cutAt(13), 0, 30)
	for name, step := range map[string][]Change{
		"Old has another number":     cutSwap(wrong, cutNumber(wrong)),
		"Old has another name":       cutSwap(m.entry(cutAt(0), 0, 50), entries[0]),
		"Old is where nothing is":    cutSwap(far, cutNumber(far)),
		"Old is absent, and name is": cutAdd(small),
	} {
		run := missTestLoop(h.looks, h.root, nil, step, make(map[block.Ref]*missTestBlock), h.fetch)
		if run.err != nil || run.wrong != "" {
			t.Errorf("%s: Missing = %v, %s, want no error (ADR 0068 §13)", name, run.err, run.wrong)
		}
	}
}

// missTestLost says whether err is or holds a *LostError.
func missTestLost(err error) bool {
	var lost *LostError
	return errors.As(err, &lost)
}

// TestMissingFalseSums covers ADR 0068 §13, An old node that claims two children or more, and
// at most one leaf of bytes. The trees are those of TestSpliceFalseSums. Each false node has
// two children of 110 bytes, which is more than its parent says.
func TestMissingFalseSums(t *testing.T) {
	// never is a block that does not exist and that no call may name.
	type falseCase struct {
		cutFalse
		never []block.Ref
	}
	for _, tc := range []struct {
		name string
		node int
		make func(b cutFalseTree, m *cutMaker) falseCase
	}{
		{"the false node is the only one left", 2, func(b cutFalseTree, m *cutMaker) falseCase {
			e := m.entry(cutAt(0), 0, 20)
			low, way := b.sound(1, cutPart(1, 0), e)
			bad := b.node(1, cutPart(1, 1),
				rulesC(0x51, cutPart(2, 2).Start, 54, 0, 110, 4),
				rulesC(0x52, cutPart(2, 3).Start, 54, 0, 110, 4))
			top := b.node(2, Whole(), low, Child{Name: bad.Name, Range: cutPart(1, 1), Sum: Sum{Nodes: 2, Bytes: 190, Count: 8}})
			return falseCase{cutFalse{Root{Size: 210, Count: 9, Depth: 2, Name: top.Name}, e, append(way, top), nil, bad}, nil}
		}},
		{"the removal is in the other half", 3, func(b cutFalseTree, m *cutMaker) falseCase {
			e := m.entry(cutAt(8), 0, 30)
			high, way := b.sound(1, cutPart(1, 1), e, m.entry(cutAt(9), 0, 30), m.entry(cutAt(10), 0, 30))
			bad := b.node(1, cutPart(2, 0),
				rulesC(0x51, cutPart(3, 0).Start, 53, 0, 110, 2),
				rulesC(0x52, cutPart(3, 1).Start, 53, 0, 110, 2))
			absent := rulesC(0x53, cutPart(2, 1).Start, 54, 1, 20, 1)
			top := b.node(2, Whole(), Child{Name: bad.Name, Range: cutPart(2, 0), Sum: Sum{Nodes: 3, Bytes: 100, Count: 5}}, absent, high)
			return falseCase{cutFalse{Root{Size: 210, Count: 9, Depth: 2, Name: top.Name}, e, append(way, top), nil, bad},
				[]block.Ref{cutRef(1, absent.Name)}}
		}},
		{"the false node is below a sound one", 2, func(b cutFalseTree, m *cutMaker) falseCase {
			e := m.entry(cutAt(0), 0, 20)
			low, way := b.sound(2, cutPart(1, 0), e)
			bad := b.node(1, cutPart(2, 2),
				rulesC(0x51, cutPart(3, 4).Start, 53, 0, 110, 2),
				rulesC(0x52, cutPart(3, 5).Start, 53, 0, 110, 2))
			absent := rulesC(0x53, cutPart(2, 3).Start, 54, 2, 95, 4)
			above := b.node(2, cutPart(1, 1), Child{Name: bad.Name, Range: cutPart(2, 2), Sum: Sum{Nodes: 2, Bytes: 95, Count: 4}}, absent)
			top := b.node(3, Whole(), low, Child{Name: above.Name, Range: cutPart(1, 1), Sum: Sum{Nodes: 2, Bytes: 190, Count: 8}})
			return falseCase{cutFalse{Root{Size: 210, Count: 9, Depth: 3, Name: top.Name}, e, append(way, top), []block.Ref{above}, bad},
				[]block.Ref{cutRef(1, absent.Name)}}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, m := newFakeBlocks(), cutNewMaker()
			l := limits{leaf: 200, node: tc.node, group: 2}
			tree := tc.make(cutFalseTree{t, f, l}, m)
			if err := checkRoot(tree.old, l); err != nil {
				t.Fatalf("the case has an old root that breaks a rule of ADR 0066 §9: %v", err)
			}
			d := missTestDirs(t, m.h, l)
			fetch := func(r block.Ref) []byte { return f.blocks[r] }
			fault := func(what string, err error) {
				t.Helper()
				if !fakeMalformed(err, tree.bad, RuleChild) || missTestLost(err) {
					t.Errorf("%s: Missing = %v, want a *MalformedError with %v of the false node %v, and no *LostError (ADR 0068 §13)", what, err,
						RuleChild, tree.bad)
				}
			}

			gone := cutGone(tree.entry)
			run := missTestLoop(d, tree.old, nil, gone, make(map[block.Ref]*missTestBlock), fetch)
			if run.wrong != "" {
				t.Fatalf("a removal: %s (ADR 0068 §13)", run.wrong)
			}
			fault("a removal", run.err)
			named := run.named()
			if !slices.Contains(named, tree.bad) {
				t.Errorf("a removal: Missing names %v, want the false node %v among them (ADR 0068 §13)", named, tree.bad)
			}
			for _, r := range tree.never {
				if slices.Contains(named, r) {
					t.Errorf("a removal: Missing names %v, want never: only the false node with the lowest range is named (ADR 0068 §13)", r)
				}
			}

			// Only the nodes that lead to the false one are held. The rest of the way is
			// missing, and so is each block that does not exist.
			top := tree.way[len(tree.way)-1]
			for _, judged := range []bool{false, true} {
				need, splits, err := d.Missing(tree.old, nil, gone, func(r block.Ref) ([]byte, bool) {
					if r == top || r == tree.bad || slices.Contains(tree.above, r) {
						return f.blocks[r], judged
					}
					return nil, false
				})
				what := fmt.Sprintf("a removal while a block of the way is missing, judged is %v", judged)
				fault(what, err)
				if need != nil || splits != nil {
					t.Errorf("%s: Missing gives %v and %v with an error, want nil and nil (ADR 0068 §13)", what, need, splits)
				}
			}

			swap := cutSwap(tree.entry, cutNumber(tree.entry))
			run = missTestLoop(d, tree.old, nil, swap, make(map[block.Ref]*missTestBlock), fetch)
			if run.wrong != "" || run.err != nil {
				t.Fatalf("another number: Missing = %v, %s, want no error (ADR 0068 §13)", run.err, run.wrong)
			}
			named = run.named()
			if len(named) != len(tree.way) || slices.ContainsFunc(named, func(r block.Ref) bool { return !slices.Contains(tree.way, r) }) {
				t.Errorf("another number: Missing names %v, want only the way %v (ADR 0068 §13)", named, tree.way)
			}
			if !slices.Equal(run.splits, make([]Splits, 1)) {
				t.Errorf("another number: the Splits are %x, want one that is zero (ADR 0068 §13)", run.splits)
			}
		})
	}
}

// TestMissingFalseSumsInline has the tree of TestSpliceFalseSumsInline, whose sound names go
// one by one. The sums come from the Splits of the steps, as a caller keeps them.
func TestMissingFalseSumsInline(t *testing.T) {
	f, m := newFakeBlocks(), cutNewMaker()
	l := limits{leaf: 100, node: 5, group: 2}
	b := cutFalseTree{t, f, l}
	var entries []Entry
	var leaves []Child
	for p := uint64(4); p < 8; p++ {
		two := []Entry{m.entry(cutAt(p), 0, 40), m.entry(cutAt(p), 1, 40)}
		p0, err := encodeLeaf(cutPart(4, p), two, l)
		ref := cutStore(t, f, seal.KindDirent, p0, err)
		entries = append(entries, two...)
		leaves = append(leaves, Child{Name: ref.Name, Range: cutPart(4, p), Sum: Sum{Bytes: 80, Count: 2}})
	}
	// The parent says 40 bytes of the false node, and its children have 120.
	bad := b.node(1, cutPart(2, 0),
		rulesC(0x51, cutPart(3, 0).Start, 53, 0, 60, 1),
		rulesC(0x52, cutPart(3, 1).Start, 53, 0, 60, 1))
	sound := b.node(1, cutPart(2, 1), leaves...)
	top := b.node(2, Whole(),
		Child{Name: bad.Name, Range: cutPart(2, 0), Sum: Sum{Nodes: 2, Bytes: 40, Count: 2}},
		Child{Name: sound.Name, Range: cutPart(2, 1), Sum: Sum{Nodes: 4, Bytes: 320, Count: 8}})
	old := Root{Size: 360, Count: 10, Depth: 2, Name: top.Name}
	if err := checkRoot(old, l); err != nil {
		t.Fatalf("the case has an old root that breaks a rule of ADR 0066 §9: %v", err)
	}

	d := missTestDirs(t, m.h, l)
	held := make(map[block.Ref]*missTestBlock)
	net := missTestNewNet()
	var done []Change
	for i, e := range entries {
		sets := func(r Range) Sums {
			out := Sums{Splits: net.sum(r)}
			for _, c := range done {
				if cutHolds(r, c.Cookie>>7) {
					out.Bytes -= int64(c.Old.Size())
					out.Count--
				}
			}
			return out
		}
		step := cutGone(e)
		run := missTestLoop(d, old, sets, step, held, func(r block.Ref) []byte { return f.blocks[r] })
		if run.wrong != "" {
			t.Fatalf("removal %d: %s (ADR 0068 §13)", i, run.wrong)
		}
		if run.err != nil {
			if !fakeMalformed(run.err, bad, RuleChild) || missTestLost(run.err) || held[bad] == nil {
				t.Errorf("removal %d: Missing = %v, want a *MalformedError with %v of the false node %v, and no *LostError (ADR 0068 §13)", i,
					run.err, RuleChild, bad)
			}
			return
		}
		if !net.take(step, run.splits) {
			t.Fatalf("removal %d: a range has a net that is not -1, 0 or 1: %v (ADR 0068 §13)", i, net)
		}
		done = append(done, step...)
	}
	t.Errorf("all sound names are gone, and Missing never gave the error of the false node %v (ADR 0068 §13)", bad)
}

// missTestFault checks that a removal or another step of a false tree ends with the error of
// the false node, which was named and then held. It gives what the calls named.
func missTestFault(t *testing.T, what string, d *Dirs, f *fakeBlocks, l limits, old Root, step []Change, bad block.Ref) []block.Ref {
	t.Helper()
	if err := checkRoot(old, l); err != nil {
		t.Fatalf("%s: the case has an old root that breaks a rule of ADR 0066 §9: %v", what, err)
	}
	run := missTestLoop(d, old, nil, step, make(map[block.Ref]*missTestBlock), func(r block.Ref) []byte { return f.blocks[r] })
	if run.wrong != "" {
		t.Fatalf("%s: %s (ADR 0068 §13)", what, run.wrong)
	}
	if !fakeMalformed(run.err, bad, RuleChild) || missTestLost(run.err) {
		t.Errorf("%s: the calls end with the Splits %x and the error %v, want a *MalformedError with %v of the false node %v, and no *LostError "+
			"(ADR 0068 §13)", what, run.splits, run.err, RuleChild, bad)
	}
	named := run.named()
	if !slices.Contains(named, bad) {
		t.Errorf("%s: Missing names %v, want the false node %v among them (ADR 0068 §13)", what, named, bad)
	}
	return named
}

// TestMissingFalseNodeAtTheLimit covers ADR 0068 §13: a node that claims two children and
// exactly one leaf of bytes is false too. A leaf holds 200 bytes, and a node 4 children.
//
// The false node is over places 0 to 3, and claims 2 leaves with 200 bytes. A sound node with
// 3 full leaves is over places 4 to 7. The upper half has a node with one child, which does
// not exist. Those are 6 leaves. The step takes two full leaves away, and the 4 that are left
// fit in one node. So the false node and the one beside it would be joined.
func TestMissingFalseNodeAtTheLimit(t *testing.T) {
	f, m := newFakeBlocks(), cutNewMaker()
	l := limits{leaf: 200, node: 4, group: 2}
	b := cutFalseTree{t, f, l}
	full := func(place uint64) []Entry {
		return []Entry{m.entry(cutAt(place), 0, 100), m.entry(cutAt(place), 1, 100)}
	}
	stays, gone := full(4), slices.Concat(full(6), full(7))
	one, _ := b.sound(0, cutPart(3, 2), stays...)
	two, _ := b.sound(0, cutPart(4, 6), gone[:2]...)
	three, _ := b.sound(0, cutPart(4, 7), gone[2:]...)
	way := b.node(1, cutPart(2, 1), one, two, three)
	bad := b.node(1, cutPart(2, 0),
		rulesC(0x51, cutPart(3, 0).Start, 53, 0, 110, 2),
		rulesC(0x52, cutPart(3, 1).Start, 53, 0, 110, 2))
	absent := rulesC(0x53, cutPart(1, 1).Start, 55, 1, 100, 2)
	top := b.node(2, Whole(),
		Child{Name: bad.Name, Range: cutPart(2, 0), Sum: Sum{Nodes: 2, Bytes: 200, Count: 4}},
		Child{Name: way.Name, Range: cutPart(2, 1), Sum: Sum{Nodes: 3, Bytes: 600, Count: 6}},
		absent)
	old := Root{Size: 900, Count: 12, Depth: 2, Name: top.Name}

	named := missTestFault(t, "a join of nodes", missTestDirs(t, m.h, l), f, l, old, cutGone(gone...), bad)
	if beside := cutRef(1, absent.Name); slices.Contains(named, beside) {
		t.Errorf("Missing names %v before the error, want only the false node beside the blocks on the ways (ADR 0068 §13)", beside)
	}
}

// TestMissingFalseNodeInLongerRange has a false node that no change needs, in a range that
// takes at most one leaf by the bytes in the parents. In a sound tree such a range has no
// split range, but the numbers of children say that it has some. A step in the node beside
// the false one then makes the range longer than one leaf. Its Splits would say that all of
// these are new. So the calls must lead to the false node (ADR 0068 §13, "A range can
// contradict itself").
//
// A leaf holds 200 bytes. The false node of level 1 says 60 or 80 bytes, and its children have
// 220. The range of it and of the node beside it has 190 bytes, and 210 after the step. In the
// last tree the false node beside the step is of level 2, and says 100 bytes.
func TestMissingFalseNodeInLongerRange(t *testing.T) {
	for _, tc := range []struct {
		name string
		node int
		add  uint64
		// make gives the false nodes from the top. The last of them gives the error.
		make func(b cutFalseTree, m *cutMaker) (old Root, bad []block.Ref)
	}{
		// The top node has three children, with 1, 3 and 1 leaves.
		{"below the top node", 3, 1, func(b cutFalseTree, m *cutMaker) (Root, []block.Ref) {
			beside, _ := b.sound(1, cutPart(2, 0), m.entry(cutAt(0), 0, 60), m.entry(cutAt(0), 1, 70))
			bad := b.node(1, cutPart(2, 1),
				rulesC(0x51, cutPart(3, 2).Start, 53, 0, 110, 2),
				rulesC(0x52, cutPart(3, 3).Start, 53, 0, 110, 2))
			upper, _ := b.sound(1, cutPart(1, 1), m.entry(cutAt(8), 0, 100), m.entry(cutAt(8), 1, 100))
			top := b.node(2, Whole(), beside,
				Child{Name: bad.Name, Range: cutPart(2, 1), Sum: Sum{Nodes: 3, Bytes: 60, Count: 3}},
				upper)
			return Root{Size: 390, Count: 7, Depth: 2, Name: top.Name}, []block.Ref{bad}
		}},
		// The lower half has a node of level 2 with four children, which have 1, 4, 1 and 4
		// leaves. The last of them does not exist, and nor does the node of the upper half.
		{"one level lower", 4, 1, func(b cutFalseTree, m *cutMaker) (Root, []block.Ref) {
			beside, _ := b.sound(1, cutPart(3, 0), m.entry(cutAt(0), 0, 50), m.entry(cutAt(0), 1, 60))
			bad := b.node(1, cutPart(3, 1),
				rulesC(0x51, cutPart(4, 2).Start, 52, 0, 110, 2),
				rulesC(0x52, cutPart(4, 3).Start, 52, 0, 110, 2))
			small, _ := b.sound(1, cutPart(3, 2), m.entry(cutAt(4), 0, 30))
			low := b.node(2, cutPart(1, 0), beside,
				Child{Name: bad.Name, Range: cutPart(3, 1), Sum: Sum{Nodes: 4, Bytes: 80, Count: 4}},
				small,
				rulesC(0x53, cutPart(3, 3).Start, 53, 4, 800, 8))
			top := b.node(3, Whole(),
				Child{Name: low.Name, Range: cutPart(1, 0), Sum: Sum{Nodes: 4, Bytes: 1020, Count: 15}},
				rulesC(0x54, cutPart(1, 1).Start, 55, 1, 400, 4))
			return Root{Size: 1420, Count: 19, Depth: 3, Name: top.Name}, []block.Ref{bad}
		}},
		// The top node has three children of level 2, with 1, 3 and 1 nodes of level 1. The
		// lower two have 90 and 100 bytes. Before the second is held, the number of leaves below
		// it is not known. Only the 1 + 3 nodes of level 1 say that the lower half is split. The
		// second keeps all rules itself. Its first child claims 3 leaves and 60 bytes, and has 2
		// leaves with 220. The other two have one leaf each, and do not exist.
		{"a false node of level 2", 3, 1, func(b cutFalseTree, m *cutMaker) (Root, []block.Ref) {
			inner, _ := b.sound(1, cutPart(2, 0), m.entry(cutAt(0), 0, 40), m.entry(cutAt(0), 1, 50))
			beside := b.node(2, cutPart(2, 0), inner)
			low := b.node(1, cutPart(4, 4),
				rulesC(0x51, cutPart(5, 8).Start, 51, 0, 110, 2),
				rulesC(0x52, cutPart(5, 9).Start, 51, 0, 110, 2))
			bad := b.node(2, cutPart(2, 1),
				Child{Name: low.Name, Range: cutPart(4, 4), Sum: Sum{Nodes: 3, Bytes: 60, Count: 3}},
				rulesC(0x53, cutPart(4, 5).Start, 52, 1, 20, 1),
				rulesC(0x54, cutPart(3, 3).Start, 53, 1, 20, 1))
			top := b.node(3, Whole(),
				Child{Name: beside.Name, Range: cutPart(2, 0), Sum: Sum{Nodes: 1, Bytes: 90, Count: 2}},
				Child{Name: bad.Name, Range: cutPart(2, 1), Sum: Sum{Nodes: 3, Bytes: 100, Count: 5}},
				rulesC(0x55, cutPart(1, 1).Start, 55, 1, 400, 4))
			return Root{Size: 590, Count: 11, Depth: 3, Name: top.Name}, []block.Ref{bad, low}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, m := newFakeBlocks(), cutNewMaker()
			l := limits{leaf: 200, node: tc.node, group: 2}
			old, bad := tc.make(cutFalseTree{t, f, l}, m)
			step := cutAdd(m.entry(cutAt(tc.add), 0, 20))
			named := missTestFault(t, "a name in the node beside it", missTestDirs(t, m.h, l), f, l, old, step, bad[len(bad)-1])
			for _, r := range bad {
				if !slices.Contains(named, r) {
					t.Errorf("Missing names %v, want the false node %v among them (ADR 0068 §13)", named, r)
				}
			}
		})
	}
}

// TestMissingFalseNodeThatPasses covers ADR 0068 §13: a node of level 2 that is false for
// certain can keep all rules, since only what is below it is wrong. If no rule needs that, the
// calls end without an error. A leaf holds 200 bytes, and a node 3 children.
//
// M is over the lower half, and has two sound nodes of level 1 with two leaves each. The first
// one has leaves of 100 and 110 bytes. N is over the upper half, and claims two children and
// 160 bytes, which one leaf holds. Its children claim 2 leaves and 80 bytes each. Those are 4
// leaves, so RuleGrid accepts them in N. They do not exist.
//
// The step takes 60 bytes. The two leaves of 100 and 50 bytes join, so M has 3 leaves, and its
// two nodes join. Then M and N have 1 + 2 nodes of level 1, which fit in one of level 2, and N
// is needed. At level 1 only the lower half fits, and no child of N meets it.
func TestMissingFalseNodeThatPasses(t *testing.T) {
	f, m := newFakeBlocks(), cutNewMaker()
	l := limits{leaf: 200, node: 3, group: 2}
	b := cutFalseTree{t, f, l}
	gone := m.entry(cutAt(2), 0, 60)
	one, _ := b.sound(0, cutPart(3, 0), m.entry(cutAt(0), 0, 100))
	two, _ := b.sound(0, cutPart(3, 1), gone, m.entry(cutAt(2), 1, 50))
	three, _ := b.sound(0, cutPart(3, 2), m.entry(cutAt(4), 0, 100), m.entry(cutAt(4), 1, 100))
	four, _ := b.sound(0, cutPart(3, 3), m.entry(cutAt(6), 0, 100), m.entry(cutAt(6), 1, 100))
	first := b.node(1, cutPart(2, 0), one, two)
	second := b.node(1, cutPart(2, 1), three, four)
	mid := b.node(2, cutPart(1, 0),
		Child{Name: first.Name, Range: cutPart(2, 0), Sum: Sum{Nodes: 2, Bytes: 210, Count: 3}},
		Child{Name: second.Name, Range: cutPart(2, 1), Sum: Sum{Nodes: 2, Bytes: 400, Count: 4}})
	below := []Child{
		rulesC(0x51, cutPart(2, 2).Start, 54, 2, 80, 4),
		rulesC(0x52, cutPart(2, 3).Start, 54, 2, 80, 4),
	}
	bad := b.node(2, cutPart(1, 1), below...)
	top := b.node(3, Whole(),
		Child{Name: mid.Name, Range: cutPart(1, 0), Sum: Sum{Nodes: 2, Bytes: 610, Count: 7}},
		Child{Name: bad.Name, Range: cutPart(1, 1), Sum: Sum{Nodes: 2, Bytes: 160, Count: 8}})
	old := Root{Size: 770, Count: 15, Depth: 3, Name: top.Name}
	if err := checkRoot(old, l); err != nil {
		t.Fatalf("the case has an old root that breaks a rule of ADR 0066 §9: %v", err)
	}

	run := missTestLoop(missTestDirs(t, m.h, l), old, nil, cutGone(gone), make(map[block.Ref]*missTestBlock),
		func(r block.Ref) []byte { return f.blocks[r] })
	if run.wrong != "" || run.err != nil {
		t.Errorf("Missing = %v, %s, want no error: the node %v keeps all rules (ADR 0068 §13)", run.err, run.wrong, bad)
	}
	named := run.named()
	for _, c := range below {
		if r := cutRef(1, c.Name); slices.Contains(named, r) {
			t.Errorf("Missing names %v, a child of the false node, want never: no range that fits at level 1 meets it (ADR 0068 §13)", r)
		}
	}
	for _, r := range []block.Ref{top, mid, bad, first, second, cutRef(0, one.Name), cutRef(0, two.Name)} {
		if !slices.Contains(named, r) {
			t.Errorf("Missing names %v, want %v among them, which is needed (ADR 0068 §13)", named, r)
		}
	}

	// Three ranges around the place are split no more: places 0 to 3 at level 0, which have 150
	// bytes, the lower half at level 1, which has 3 leaves, and all hashes at level 2.
	want := []Splits{{Undone: [MaxDepth]uint64{1 << 54, 1 << 55, 1 << 56}}}
	if !slices.Equal(run.splits, want) {
		t.Errorf("the Splits are %x, want %x (ADR 0068 §13)", run.splits, want)
	}
}

// TestMissingOneBlockTwice covers ADR 0068 §13, The result has no Ref twice, and ADR 0066 §9,
// No block can be sound at two places. A false top node has one leaf for both halves. A step
// that changes both halves needs it at both places, and names it once. It fits only in the
// lower half.
func TestMissingOneBlockTwice(t *testing.T) {
	f, m := newFakeBlocks(), cutNewMaker()
	l := limits{leaf: 100, node: 4, group: 2}
	b := cutFalseTree{t, f, l}
	low, _ := b.sound(0, cutPart(1, 0), m.pair(cutAt(0))...)
	high := low
	high.Range = cutPart(1, 1)
	top := b.node(1, Whole(), low, high)
	x := cutRef(0, low.Name)
	old := Root{Size: 200, Count: 4, Depth: 1, Name: top.Name}
	if err := checkRoot(old, l); err != nil {
		t.Fatalf("the case has an old root that breaks a rule of ADR 0066 §9: %v", err)
	}
	d := missTestDirs(t, m.h, l)
	step := cutAdd(m.entry(cutAt(1), 0, 30), m.entry(cutAt(9), 0, 30))

	run := missTestLoop(d, old, nil, step, make(map[block.Ref]*missTestBlock), func(r block.Ref) []byte { return f.blocks[r] })
	if want := [][]block.Ref{{top}, {x}}; run.wrong != "" || !missTestSameRounds(run.rounds, want) {
		t.Errorf("the calls name %v, want %v: the leaf once (ADR 0068 §13) %s", run.rounds, want, run.wrong)
	}
	if !fakeMalformed(run.err, x, RuleRange) || missTestLost(run.err) {
		t.Errorf("with the leaf held, Missing = %v, want a *MalformedError with %v of %v (ADR 0066 §9)", run.err, RuleRange, x)
	}
	need, splits, err := d.Missing(old, nil, step, func(r block.Ref) ([]byte, bool) { return f.blocks[r], true })
	if need != nil || splits != nil || !fakeMalformed(err, x, RuleRange) || missTestLost(err) {
		t.Errorf("with judged blocks, Missing = %v, %v, %v, want nil, nil and a *MalformedError with %v of %v (ADR 0068 §13)", need, splits, err,
			RuleRange, x)
	}
}

// TestMissingInvalid covers the contract of Missing: ErrInvalid comes after an error of the
// root, and before any judgement of a held block.
func TestMissingInvalid(t *testing.T) {
	m := cutNewMaker()
	stored := m.pairs(0, 4, 8)
	h := missTestHand(t, "invalid arguments", m, limits{100, 4, 2}, stored...)
	good, next := m.entry(cutAt(12), 0, 30), m.entry(cutAt(13), 0, 30)
	with := func(change func(e *Entry)) Entry {
		e := good
		change(&e)
		m.h[e.Name] = cutAt(12)
		return e
	}
	sums := func(s Sums) func(Range) Sums { return func(Range) Sums { return s } }

	type invalidCase struct {
		name string
		root Root
		sets func(Range) Sums
		step []Change
	}
	cases := []invalidCase{
		{"no step, nil", h.root, nil, nil},
		{"no step, empty", h.root, nil, []Change{}},
		{"one cookie twice", h.root, nil, append(cutAdd(good), cutAdd(good)...)},
		{"cookies that descend", h.root, nil, append(cutAdd(next), cutAdd(good)...)},
		{"New has another cookie than the change", h.root, nil, []Change{{Cookie: good.Cookie, New: next}}},
		{"Old has another cookie than the change", h.root, nil, []Change{{Cookie: stored[1].Cookie, Old: stored[0]}}},
		{"the sets take more bytes than there are", h.root, sums(Sums{Bytes: -400}), cutAdd(good)},
		{"the sets take more names than there are", h.root, sums(Sums{Count: -8}), cutAdd(good)},
		{"the sets and the step take more than there is", h.root, sums(Sums{Bytes: -280, Count: -5}), cutGone(stored[0])},
		{"a removal from an empty directory", Root{}, nil, cutGone(good)},
	}
	for _, e := range []struct {
		name  string
		entry Entry
	}{
		{"a name of 0 bytes", with(func(e *Entry) { e.Name = "" })},
		{"a name of 256 bytes", with(func(e *Entry) { e.Name = strings.Repeat("x", 256) })},
		{"the name dot", with(func(e *Entry) { e.Name = "." })},
		{"a name with a slash", with(func(e *Entry) { e.Name = "a/b" })},
		{"a name with NUL", with(func(e *Entry) { e.Name = "a\x00b" })},
		{"number 1", with(func(e *Entry) { e.Number = 1 })},
		{"number 2^39", with(func(e *Entry) { e.Number = 1 << 39 })},
		{"type 3", with(func(e *Entry) { e.Type = 3 })},
		{"a cookie that is not the hash of the name", with(func(e *Entry) { e.Cookie += 128 })},
		{"a cookie with bit 63", m.entry(cutAt(12)|1<<56, 0, 30)},
	} {
		cases = append(cases,
			invalidCase{"New: " + e.name, h.root, nil, cutAdd(e.entry)},
			invalidCase{"Old: " + e.name, h.root, nil, cutGone(e.entry)},
			invalidCase{"Old and New: " + e.name, h.root, nil, cutSwap(e.entry, e.entry)})
	}
	for _, tc := range cases {
		for what, held := range map[string]func(block.Ref) ([]byte, bool){
			"nothing is held":            func(block.Ref) ([]byte, bool) { return nil, false },
			"each held block is damaged": func(block.Ref) ([]byte, bool) { return []byte("damaged"), false },
		} {
			need, splits, err := h.looks.Missing(tc.root, tc.sets, tc.step, held)
			if need != nil || splits != nil || !errors.Is(err, ErrInvalid) {
				t.Errorf("%s, %s: Missing = %v, %v, %v, want nil, nil and ErrInvalid (ADR 0068 §13)", tc.name, what, need, splits, err)
			}
		}
	}
	if need, splits, err := h.looks.Missing(h.root, nil, cutAdd(good), nil); need != nil || splits != nil || !errors.Is(err, ErrInvalid) {
		t.Errorf("without a held, Missing = %v, %v, %v, want nil, nil and ErrInvalid (ADR 0068 §13)", need, splits, err)
	}

	// Sums that only the top node shows to be wrong. The stored tree has 2 split ranges at
	// level 0: all hashes, and the lower half.
	top := h.at(1, Whole())
	for name, sets := range map[string]func(Range) Sums{
		"an inner range has more than all hashes": func(r Range) Sums {
			if r == Whole() {
				return Sums{}
			}
			return Sums{Bytes: 1000, Count: 10}
		},
		"fewer than 0 split ranges": sums(Sums{Splits: [MaxDepth]int64{-5}}),
	} {
		need, splits, err := h.looks.Missing(h.root, sets, cutAdd(good), func(r block.Ref) ([]byte, bool) {
			if r == top {
				return h.content[r], false
			}
			return nil, false
		})
		if need != nil || splits != nil || !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: Missing = %v, %v, %v, want nil, nil and ErrInvalid (ADR 0068 §13)", name, need, splits, err)
		}
	}

	// The sets say one split range too many in each range. The upper half has 100 bytes, so it
	// fits in one leaf before the step, and yet it counts 0 + 1 split ranges. No sum is below 0:
	// the lower half counts 1 + 1, and all hashes 2 + 1. With true sums the step is valid, and
	// makes the third leaf two. The error comes only when nothing is missing.
	more := sums(Sums{Splits: [MaxDepth]int64{1}})
	all := make(map[block.Ref]*missTestBlock)
	for _, b := range h.list {
		all[b.ref] = &missTestBlock{p: bytes.Clone(h.content[b.ref])}
	}
	for _, tc := range []struct {
		name  string
		held  map[block.Ref]*missTestBlock
		calls bool
	}{
		{"all blocks are held", all, false},
		{"nothing is held at first", make(map[block.Ref]*missTestBlock), true},
	} {
		run := missTestLoop(h.looks, h.root, more, cutAdd(good), tc.held, h.fetch)
		if run.wrong != "" || !errors.Is(run.err, ErrInvalid) || (len(run.rounds) > 0) != tc.calls {
			t.Errorf("a range that fits has a split range, %s: Missing = %v after it named %s, %s, want ErrInvalid when nothing is missing "+
				"(ADR 0068 §13)", tc.name, run.err, h.text(run.named()), run.wrong)
		}
	}

	// The same for a directory that has no blocks. It has at most 40 bytes before the step, and
	// 70 after it, so each range fits. In the sound case of the empty one, the sets have added
	// one name at place 4.
	one := m.entry(cutAt(4), 0, 30)
	inline, _ := build([]Entry{one}, limits{100, 4, 2})
	if inline.Name != (seal.Name{}) || inline.Count != 1 {
		t.Fatalf("the case has the root %s, want one name in the record", cutShow(inline))
	}
	for _, tc := range []struct {
		name  string
		root  Root
		sets  func(Range) Sums
		wrong bool
	}{
		{"an empty directory with a split range", Root{}, sums(Sums{Bytes: 40, Count: 1, Splits: [MaxDepth]int64{1}}), true},
		{"an inline directory with a split range", inline, sums(Sums{Splits: [MaxDepth]int64{1}}), true},
		{"an empty directory", Root{}, func(r Range) Sums {
			if cutHolds(r, cutAt(4)) {
				return Sums{Bytes: 40, Count: 1}
			}
			return Sums{}
		}, false},
		{"an inline directory", inline, sums(Sums{}), false},
	} {
		run := missTestLoop(h.looks, tc.root, tc.sets, cutAdd(good), make(map[block.Ref]*missTestBlock), h.fetch)
		if run.wrong != "" || len(run.rounds) > 0 {
			t.Errorf("%s: Missing names %v, %s, want nothing: there are no blocks (ADR 0068 §13)", tc.name, run.named(), run.wrong)
		}
		if tc.wrong && !errors.Is(run.err, ErrInvalid) {
			t.Errorf("%s: Missing = %v with the Splits %x, want ErrInvalid (ADR 0068 §13)", tc.name, run.err, run.splits)
		}
		if !tc.wrong && (run.err != nil || !slices.Equal(run.splits, make([]Splits, 1))) {
			t.Errorf("%s: Missing = %v with the Splits %x, want nil and one that is zero (ADR 0068 §13)", tc.name, run.err, run.splits)
		}
	}

	// The root is judged before the arguments.
	for _, tc := range []struct {
		name   string
		change func(r *Root)
		rule   Rule
	}{
		{"depth 4", func(r *Root) { r.Depth = 4 }, RuleRootDepth},
		{"count 0", func(r *Root) { r.Count = 0 }, RuleRootSize},
		{"no name", func(r *Root) { r.Name = seal.Name{} }, RuleRootShape},
	} {
		root := h.root
		tc.change(&root)
		need, splits, err := h.looks.Missing(root, nil, nil, nil)
		rulesRefused(t, err, tc.rule)
		if need != nil || splits != nil || missTestLost(err) {
			t.Errorf("a root with %s: Missing = %v, %v, %v, want nil, nil and a plain *MalformedError (ADR 0068 §13)", tc.name, need, splits, err)
		}
	}

	// The neighbour of all of them is sound.
	h.names(append(cutAdd(good), cutAdd(next)...), h.at(1, Whole()), h.at(0, cutPart(1, 1)))
}

// TestMissingTooDeep covers ErrTooDeep of ADR 0068 §13. A leaf holds 100 bytes, and a node 2
// children. Eight full leaves make a tree of depth 3, and a ninth leaf needs a fourth level.
func TestMissingTooDeep(t *testing.T) {
	open := func(name string) (*missTestDir, *cutMaker, []Entry) {
		m := cutNewMaker()
		full := m.pairs(0, 2, 4, 6, 8, 10, 12, 14)
		h := missTestHand(t, name, m, limits{100, 2, 2}, full...)
		if h.root.Depth != 3 {
			t.Fatalf("the case has the depth %d, want 3", h.root.Depth)
		}
		return h, m, full
	}

	// step also checks that the error comes only when nothing is missing.
	h, m, full := open("one name more")
	run := h.step(cutAdd(m.entry(cutAt(1), 0, 20)))
	if !errors.Is(run.err, ErrTooDeep) || missTestLost(run.err) || len(run.rounds) == 0 {
		t.Errorf("one name more: Missing = %v after %d calls that named a block, want ErrTooDeep after at least one (ADR 0068 §13)", run.err,
			len(run.rounds))
	}
	h.step(cutGone(full[0]))
	h.step(cutAdd(m.entry(cutAt(1), 0, 20)))
	h.point()

	// Between its two changes, a rename has a name too many in the leaf of place 2. The new
	// name comes once before the old one, and once behind it.
	for name, hash := range map[string]uint64{"to a lower hash": 2 << 52, "to a higher hash": cutAt(3)} {
		h, m, full := open("a rename " + name)
		run := h.step(cutBatch(cutGone(full[2]), cutAdd(m.entry(hash, 0, 20))))
		if run.err != nil {
			t.Errorf("a rename %s: Missing = %v, want nil: only the state after the whole step counts (ADR 0068 §13)", name, run.err)
			continue
		}
		h.point()
	}
}

// TestMissingFull covers ErrFull of ADR 0068 §13. The top node says nearly 2^32 entries, most
// of them below a node that does not exist. The sets have added one name, and the step adds
// another one.
func TestMissingFull(t *testing.T) {
	for _, tc := range []struct {
		name  string
		count uint32
		full  bool
	}{
		{"one name more than the most", MaxEntries - 1, true},
		{"the last name that fits", MaxEntries - 2, false},
	} {
		m, f := cutNewMaker(), newFakeBlocks()
		l := limits{leaf: 100, node: 2, group: 2}
		b := cutFalseTree{t, f, l}
		one, _ := b.sound(0, cutPart(2, 0), m.entry(cutAt(0), 0, 30), m.entry(cutAt(1), 0, 30))
		two, _ := b.sound(0, cutPart(2, 1), m.entry(cutAt(4), 0, 30), m.entry(cutAt(5), 0, 30))
		low := b.node(1, cutPart(1, 0), one, two)
		high := rulesC(0x77, rulesHalf, 55, 2, 20*uint64(tc.count-4), tc.count-4)
		top := b.node(2, Whole(), Child{Name: low.Name, Range: cutPart(1, 0), Sum: Sum{Nodes: 2, Bytes: 120, Count: 4}}, high)
		old := Root{Size: 120 + high.Sum.Bytes, Count: tc.count, Depth: 2, Name: top.Name}

		sets := func(r Range) Sums {
			if cutHolds(r, cutAt(3)) {
				return Sums{Bytes: 20, Count: 1}
			}
			return Sums{}
		}
		run := missTestLoop(missTestDirs(t, m.h, l), old, sets, cutAdd(m.entry(cutAt(2), 0, 20)), make(map[block.Ref]*missTestBlock),
			func(r block.Ref) []byte { return f.blocks[r] })
		if run.wrong != "" {
			t.Fatalf("%s: %s (ADR 0068 §13)", tc.name, run.wrong)
		}
		want := []block.Ref{top, low, cutRef(0, one.Name)}
		if named := run.named(); !slices.Equal(named, want) {
			t.Errorf("%s: Missing names %v, want the way %v, before any other error (ADR 0068 §13)", tc.name, named, want)
		}
		if tc.full && (!errors.Is(run.err, ErrFull) || missTestLost(run.err)) || !tc.full && run.err != nil {
			t.Errorf("%s: Missing = %v, want ErrFull: %v (ADR 0068 §13)", tc.name, run.err, tc.full)
		}
	}
}

// TestMissingJudgesHeldBlocks covers ADR 0068 §13, Each held block is judged at each call.
// The error comes also while other blocks are missing, and the first fault from the top down
// is the one that counts.
func TestMissingJudgesHeldBlocks(t *testing.T) {
	m := cutNewMaker()
	entries := m.pairs(0, 2, 4, 6, 8, 12)
	l := limits{100, 3, 2}
	h := missTestHand(t, "held blocks", m, l, entries...)
	step := cutBatch(cutSwap(entries[0], cutNumber(entries[0])), cutSwap(entries[8], cutNumber(entries[8])))
	top, first, last := h.at(2, Whole()), h.at(1, cutPart(2, 0)), h.at(1, cutPart(1, 1))
	low, high := h.at(0, cutPart(3, 0)), h.at(0, cutPart(2, 2))

	patch := func(r block.Ref, offset int, b byte) []byte { return rulesPatch(h.content[r], offset, b) }
	children := slices.Clone(h.places[first].children)
	children[1].Sum.Bytes = 90
	less, err := encodeNode(1, cutPart(2, 0), false, children, l)
	if err != nil {
		t.Fatalf("a block of the case: %v", err)
	}

	always, once := []bool{false, true}, []bool{false}
	for _, tc := range []struct {
		name string

		// judged has what held says of the blocks. good are right, and those in bad are not.
		judged []bool
		good   []block.Ref
		bad    map[block.Ref][]byte

		ref  block.Ref
		rule Rule
	}{
		{"the top node has a wrong magic", always, nil, map[block.Ref][]byte{top: patch(top, 0, 'X')}, top, RuleMagic},
		{"a node has a reserved byte", always, []block.Ref{top}, map[block.Ref][]byte{first: patch(first, 8, 1)}, first, RuleReserved},
		{"a node says another level", always, []block.Ref{top}, map[block.Ref][]byte{last: patch(last, 5, 2)}, last, RuleLevel},
		{"a node has other sums than its parent says", always, []block.Ref{top}, map[block.Ref][]byte{first: less}, first, RuleChild},
		{"a node of a newer version", always, []block.Ref{top}, map[block.Ref][]byte{first: patch(first, 4, fakeLater)}, first, RuleVersion},
		{"a leaf of a newer version", once, []block.Ref{top, first}, map[block.Ref][]byte{low: patch(low, 4, fakeLater)}, low, RuleVersion},
		{"a leaf has a reserved byte", once, []block.Ref{top, first}, map[block.Ref][]byte{low: patch(low, 8, 1)}, low, RuleReserved},
		{"a leaf is empty", once, []block.Ref{top, first}, map[block.Ref][]byte{low: {}}, low, RuleLength},
		{"a node is empty", once, []block.Ref{top}, map[block.Ref][]byte{first: {}}, first, RuleLength},
		{"a leaf has fewer bytes than its parent says", always, []block.Ref{top, first}, map[block.Ref][]byte{low: rulesLeaf(entries[0])}, low,
			RuleChild},
		{"a leaf has more names than its parent says", always, []block.Ref{top, first}, map[block.Ref][]byte{
			low: rulesLeaf(entries[0], m.entry(cutAt(1), 0, 30), m.entry(cutAt(1), 1, 20))}, low, RuleChild},
		{"a leaf has a name outside its range", always, []block.Ref{top, first}, map[block.Ref][]byte{
			low: rulesLeaf(entries[0], m.entry(cutAt(2), 0, 50))}, low, RuleRange},
		{"the top node and one below it are bad", always, nil, map[block.Ref][]byte{top: patch(top, 0, 'X'), first: patch(first, 0, 'X')}, top,
			RuleMagic},
		{"a leaf and a later node are bad", always, []block.Ref{top, first}, map[block.Ref][]byte{low: rulesLeaf(entries[0]), last: patch(last, 0, 'X')},
			last, RuleMagic},
		{"two leaves are bad", always, []block.Ref{top, first, last}, map[block.Ref][]byte{
			low: rulesLeaf(entries[0]), high: rulesLeaf(entries[8])}, low, RuleChild},
	} {
		for _, judged := range tc.judged {
			need, splits, err := h.looks.Missing(h.root, nil, step, func(r block.Ref) ([]byte, bool) {
				if p, ok := tc.bad[r]; ok {
					return p, judged
				}
				if slices.Contains(tc.good, r) {
					return h.content[r], judged
				}
				return nil, false
			})
			if need != nil || splits != nil || !fakeMalformed(err, tc.ref, tc.rule) || missTestLost(err) {
				t.Errorf("%s, judged is %v: Missing = %v, %v, %v, want nil, nil and a *MalformedError with %v of %s, and no *LostError (ADR 0068 §13)",
					tc.name, judged, need, splits, err, tc.rule, h.text([]block.Ref{tc.ref}))
			}
		}
	}

	// In the Leaf form the record is the parent.
	leaf := missTestHand(t, "the Leaf form", m, l, entries[:2]...)
	only := leaf.at(0, Whole())
	for _, judged := range always {
		_, _, err := leaf.looks.Missing(leaf.root, nil, step[:1], func(block.Ref) ([]byte, bool) { return rulesLeaf(entries[0]), judged })
		if !fakeMalformed(err, only, RuleChild) || missTestLost(err) {
			t.Errorf("the only leaf does not match the record, judged is %v: Missing = %v, want a *MalformedError with %v of %v (ADR 0068 §13)", judged,
				err, RuleChild, only)
		}
	}

	// A name whose hash is not that of its cookie. The step does not change it.
	hasher := maps.Clone(m.h)
	hasher[entries[1].Name] = cutAt(9)
	_, _, err = missTestDirs(t, hasher, l).Missing(h.root, nil, step, func(r block.Ref) ([]byte, bool) { return h.content[r], false })
	if !fakeMalformed(err, low, RuleHash) || missTestLost(err) {
		t.Errorf("a leaf has a name with another hash: Missing = %v, want a *MalformedError with %v of %v (ADR 0068 §13)", err, RuleHash, low)
	}
}

// TestMissingIsPure covers ADR 0068 §13, What holds for both: calls at the same time share all
// arguments and give the same result, and change no held block. The Blocks of these Dirs
// fails the test at each call of Name and Fetch.
func TestMissingIsPure(t *testing.T) {
	const calls = 16
	h, a, b, _, d := missTestThree(t, "calls at the same time")
	h.step(cutGone(a[0]))
	step := cutBatch(cutGone(b[0]), cutSwap(d[0], cutNumber(d[0])))
	given := slices.Clone(step)
	held := make(map[block.Ref][]byte)
	for round := 0; ; round++ {
		if round == 10 {
			t.Fatalf("Missing still names a block after %d rounds (ADR 0068 §13)", round)
		}
		var needs [calls][]block.Ref
		var splits [calls][]Splits
		var errs [calls]error
		var wg sync.WaitGroup
		start := make(chan struct{})
		for i := range calls {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				needs[i], splits[i], errs[i] = h.looks.Missing(h.root, h.sum, step, func(r block.Ref) ([]byte, bool) { return held[r], i%2 == 0 })
			}()
		}
		close(start)
		wg.Wait()
		for i := range calls {
			if errs[i] != nil || !slices.Equal(needs[i], needs[0]) || !slices.Equal(splits[i], splits[0]) {
				t.Errorf("with %d held blocks, call %d of %d at once = %s, %x and %v, want %s, %x and nil (ADR 0068 §13)", len(held), i, calls,
					h.text(needs[i]), splits[i], errs[i], h.text(needs[0]), splits[0])
			}
		}
		for r, p := range held {
			if !bytes.Equal(p, h.content[r]) {
				t.Errorf("with %d held blocks, Missing changed %s (ADR 0068 §13)", len(held), h.text([]block.Ref{r}))
			}
		}
		if !slices.Equal(step, given) {
			t.Fatalf("Missing changed the step (ADR 0068 §13)")
		}
		if t.Failed() || len(needs[0]) == 0 {
			break
		}
		for _, r := range needs[0] {
			held[r] = bytes.Clone(h.content[r])
		}
	}
	if len(held) != 5 {
		t.Errorf("the calls named %d blocks, want the top and all 4 leaves (ADR 0068 §13)", len(held))
	}
}
