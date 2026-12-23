package tree

// The fake Blocks of ADR 0064 §13, the held fetches, and the wrapper that calls
// ReadAt. "How these tests judge without relying on time" in §13 says why each of
// them is as it is.

import (
	"context"
	"crypto/sha256"
	"fmt"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
	"weak"

	"strata/internal/block"
	"strata/internal/seal"
)

// gridTestPatience bounds each wait inside a fetch, and the wait for goroutines
// that end.
const gridTestPatience = 5 * time.Second

// gridTestFetch is one call of Fetch.
type gridTestFetch struct {
	ref       block.Ref
	goroutine int
	ctx       context.Context

	// held is true if the script held this fetch.
	held bool

	// n is the length that was returned, or -1 if nothing was.
	n   int
	err error

	// ended is ctx.Err() at the start of the fetch. It is recorded only during a
	// splice, since other tests count the calls of Err.
	ended error
}

// leaf is true for a fetch of anything but a node.
func (f gridTestFetch) leaf() bool {
	return f.ref.Kind != seal.KindIndirect
}

// gridTestGiven is a copy that a fetch returned while the fake judges. It does
// not keep the copy.
type gridTestGiven struct {
	ref       block.Ref
	goroutine int
	copy      weak.Pointer[byte]

	// level is that of the node, if a walk or a check is judged. A leaf is at -1.
	level int
}

// gridTestBlocks is a Blocks over a map.
type gridTestBlocks struct {
	t testing.TB

	mu     sync.Mutex
	blocks map[block.Ref][]byte
	names  int
	log    []*gridTestFetch

	// The fetches in progress, those of leaves among them, and the most of those.
	active     int
	leaves     int
	mostLeaves int

	// caller is the goroutine that called ReadAt, as gridTestRead says.
	caller int
	script *gridTestScript

	// heeds makes Fetch return ctx.Err() if ctx has ended.
	heeds bool

	// judges makes each Fetch check that its goroutine let go of all that it got
	// before (ADR 0064 §13, test 14).
	judges bool
	given  []gridTestGiven

	// walks is true during a call of gridTestWalk. level is then that of the item
	// that visit was given last, and so that of the node that is fetched next.
	walks bool
	level int

	// nests says that visit makes fetches of its own.
	nests bool

	// acts has the action of each fetch of a Ref, for some nodes.
	acts map[block.Ref]gridTestAction

	// naming is what Name does. A nil one gives the true Ref. namers has the
	// goroutine of each call.
	naming gridTestNaming
	namers []int

	// checks is true during a call of gridTestCheck. running is then the largest
	// number of goroutines that a call of Fetch or Name saw.
	checks  bool
	running int

	// lacks says that the test expects a fetch of a block that is not in blocks.
	lacks bool

	// mostAll is the largest number of fetches of any kind in progress at once.
	mostAll int

	// splices is true during a call of gridTestSplice. running is then counted as
	// for a check, nameCalls has each call of Name, and returned what each fetch
	// returned.
	splices   bool
	nameCalls []gridTestNameCall
	returned  []gridTestReturn

	// leafAct is the action of each fetch of a leaf during a splice, if it is set.
	leafAct gridTestAction
}

// gridTestNameCall is a call of Name during a splice, with the number of fetches
// that had begun by then, and of those that were in progress.
type gridTestNameCall struct {
	kind      seal.Kind
	goroutine int
	fetches   int
	active    int
}

// gridTestReturn is a slice that a fetch returned, and a copy of its bytes.
type gridTestReturn struct {
	ref  block.Ref
	p    []byte
	want []byte
}

// gridTestNaming is what a call of Name does.
type gridTestNaming func(k seal.Kind, plaintext []byte) (block.Ref, error)

func gridTestNewBlocks(t testing.TB) *gridTestBlocks {
	return &gridTestBlocks{t: t, blocks: make(map[block.Ref][]byte)}
}

// gridTestRef is the Ref of a block in a plain filesystem.
func gridTestRef(k seal.Kind, plaintext []byte) block.Ref {
	return block.Ref{Kind: k, Name: seal.Name(sha256.Sum256(plaintext))}
}

func (b *gridTestBlocks) Name(k seal.Kind, plaintext []byte) (block.Ref, error) {
	goroutine := gridTestGoroutine()
	b.mu.Lock()
	b.names++
	b.namers = append(b.namers, goroutine)
	naming := b.naming
	if b.checks {
		b.running = max(b.running, runtime.NumGoroutine())
		if k != seal.KindIndirect {
			b.t.Errorf("Check calls Name for a block of kind %v, want only nodes (ADR 0064 §6, The test surface, P5)", k)
		}
	}
	if b.splices {
		b.running = max(b.running, runtime.NumGoroutine())
		b.nameCalls = append(b.nameCalls, gridTestNameCall{kind: k, goroutine: goroutine, fetches: len(b.log), active: b.active})
	}
	b.mu.Unlock()
	if naming != nil {
		return naming(k, plaintext)
	}
	return gridTestRef(k, plaintext), nil
}

// onName makes every call of Name do act.
func (b *gridTestBlocks) onName(act gridTestNaming) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.naming = act
}

// setCheck says whether a check runs.
func (b *gridTestBlocks) setCheck(checks bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.checks, b.running = checks, 0
}

// setSplice says whether a splice runs.
func (b *gridTestBlocks) setSplice(splices bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.splices, b.running = splices, 0
}

// spliced is what a splice did beside its fetches: its calls of Name, what the
// fetches returned, and the largest number of goroutines that were seen.
func (b *gridTestBlocks) spliced() (calls []gridTestNameCall, returned []gridTestReturn, running int) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return slices.Clone(b.nameCalls), slices.Clone(b.returned), b.running
}

// mostAtOnce is the largest number of fetches that were in progress at once.
func (b *gridTestBlocks) mostAtOnce() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.mostAll
}

// heightOf is levelOf for a block that the fake has. ok is false for another.
func (b *gridTestBlocks) heightOf(ref block.Ref) (level int, ok bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	_, ok = b.blocks[ref]
	return b.levelOf(ref), ok
}

// has says whether the fake has the block ref.
func (b *gridTestBlocks) has(ref block.Ref) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	_, ok := b.blocks[ref]
	return ok
}

// calls is what a check needs of the calls of Name, and of the goroutines that
// were seen.
func (b *gridTestBlocks) calls() (namers []int, running int) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return slices.Clone(b.namers), b.running
}

// levelOf is the level of the block ref by byte 5 of its stored plaintext (ADR
// 0064 §1). A leaf is below level 0. b.mu is held.
func (b *gridTestBlocks) levelOf(ref block.Ref) int {
	if ref.Kind != seal.KindIndirect {
		return -1
	}
	if p := b.blocks[ref]; len(p) > 5 {
		return int(p[5])
	}
	return 0
}

// put stores plaintext under ref, whatever its true name is.
func (b *gridTestBlocks) put(ref block.Ref, plaintext []byte) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.blocks[ref] = plaintext
}

// add stores plaintext under its true name.
func (b *gridTestBlocks) add(k seal.Kind, plaintext []byte) block.Ref {
	ref := gridTestRef(k, plaintext)
	b.put(ref, plaintext)
	return ref
}

func (b *gridTestBlocks) remove(ref block.Ref) {
	b.mu.Lock()
	defer b.mu.Unlock()
	delete(b.blocks, ref)
}

// change replaces the block of ref by what edit makes of a copy of it.
func (b *gridTestBlocks) change(ref block.Ref, edit func(p []byte) []byte) {
	b.mu.Lock()
	defer b.mu.Unlock()
	p, ok := b.blocks[ref]
	if !ok {
		b.t.Errorf("the test changes the block %v, which the fake does not have", ref)
	}
	b.blocks[ref] = edit(slices.Clone(p))
}

// clear forgets the fetches and the names of earlier calls.
func (b *gridTestBlocks) clear() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.names, b.mostLeaves, b.mostAll = 0, 0, 0
	b.log, b.given, b.namers = nil, nil, nil
	b.nameCalls, b.returned = nil, nil
}

// fetches is a copy of the log.
func (b *gridTestBlocks) fetches() []gridTestFetch {
	b.mu.Lock()
	defer b.mu.Unlock()
	log := make([]gridTestFetch, len(b.log))
	for i, f := range b.log {
		log[i] = *f
	}
	return log
}

// named is the number of calls of Name.
func (b *gridTestBlocks) named() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.names
}

// most is the largest number of leaf fetches that were in progress at once.
func (b *gridTestBlocks) most() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.mostLeaves
}

func (b *gridTestBlocks) inProgress() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.active
}

func (b *gridTestBlocks) setCaller(goroutine int) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.caller = goroutine
}

func (b *gridTestBlocks) callerIs() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.caller
}

func (b *gridTestBlocks) setScript(s *gridTestScript) {
	b.mu.Lock()
	defer b.mu.Unlock()
	s.release = make(chan struct{})
	b.script = s
}

// onFetch makes every fetch of the node ref do act.
func (b *gridTestBlocks) onFetch(ref block.Ref, act gridTestAction) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.acts == nil {
		b.acts = make(map[block.Ref]gridTestAction)
	}
	b.acts[ref] = act
}

// meet makes the fetches of these nodes, which are different ones, wait until all of
// them are in progress. Then each returns its block, or the error for a missing one.
func (b *gridTestBlocks) meet(refs ...block.Ref) {
	var mu sync.Mutex
	arrived := 0
	all := make(chan struct{})
	for _, ref := range refs {
		b.onFetch(ref, func(ctx context.Context, b *gridTestBlocks, r block.Ref) ([]byte, error) {
			mu.Lock()
			arrived++
			if arrived == len(refs) {
				close(all)
			}
			mu.Unlock()
			select {
			case <-all:
			case <-time.After(gridTestPatience):
				b.t.Errorf("after %v the %d nodes of one level are not all in progress at once (ADR 0064 §6)", gridTestPatience, len(refs))
			}
			return gridTestGood(ctx, b, r)
		})
	}
}

// setWalk says whether a walk runs, and the level of its last item.
func (b *gridTestBlocks) setWalk(walks bool, level int) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.walks, b.level = walks, level
}

// count is the number of fetches so far.
func (b *gridTestBlocks) count() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return len(b.log)
}

func (b *gridTestBlocks) Fetch(ctx context.Context, r block.Ref) ([]byte, error) {
	f := &gridTestFetch{ref: r, goroutine: gridTestGoroutine(), ctx: ctx, n: -1}

	b.mu.Lock()
	s := b.script
	act, last := b.arrive(s, f)
	if chosen := b.acts[r]; chosen != nil && !f.leaf() {
		act = chosen
	}
	level := b.level
	if b.checks {
		level = b.levelOf(r)
		b.running = max(b.running, runtime.NumGoroutine())
	}
	if b.splices {
		b.running = max(b.running, runtime.NumGoroutine())
		f.ended = ctx.Err()
		if f.leaf() && b.leafAct != nil {
			act = b.leafAct
		}
	}
	b.log = append(b.log, f)
	b.active++
	b.mostAll = max(b.mostAll, b.active)
	if f.leaf() {
		b.leaves++
		b.mostLeaves = max(b.mostLeaves, b.leaves)
	}
	judges := b.judges
	b.mu.Unlock()

	// Deferred, so that a panic and a Goexit count too.
	defer func() {
		b.mu.Lock()
		defer b.mu.Unlock()
		b.active--
		if f.leaf() {
			b.leaves--
		}
	}()

	if judges {
		b.judge(f.goroutine, level)
	}
	if f.held {
		s.hold(b.t, last)
	}
	if act == nil {
		act = gridTestGood
	}
	p, err := act(ctx, b, r)

	b.mu.Lock()
	defer b.mu.Unlock()
	f.err = err
	if err == nil {
		f.n = len(p)
	}
	if judges && len(p) > 0 {
		b.given = append(b.given, gridTestGiven{ref: r, goroutine: f.goroutine, copy: weak.Make(&p[0]), level: level})
	}
	if b.splices && err == nil {
		b.returned = append(b.returned, gridTestReturn{ref: r, p: p, want: slices.Clone(p)})
	}
	return p, err
}

// judge checks that nothing holds a block that goroutine got earlier in this
// call. The blocks of other goroutines are not judged (ADR 0064 §13).
//
// A walk and a check hold the nodes above the block of level that they fetch. So
// for each higher level the copy that was given last there is left out. It is
// told by its place in given and not by its name, since one name can be at
// several places.
func (b *gridTestBlocks) judge(goroutine, level int) {
	runtime.GC()
	b.mu.Lock()
	defer b.mu.Unlock()
	above := make(map[int]int)
	if b.walks || b.checks {
		for i, g := range b.given {
			if g.goroutine == goroutine && g.level > level {
				above[g.level] = i
			}
		}
	}
	for i, g := range b.given {
		if place, ok := above[g.level]; ok && place == i {
			continue
		}
		if b.walks && g.goroutine == goroutine && g.copy.Value() != nil {
			b.t.Errorf("at the fetch of a node of level %d, block %d that the walk got, %v of level %d, is still held, and it is not "+
				"above that node (ADR 0064 §11, §13 test 19)", level, i, g.ref, g.level)
			continue
		}
		if b.checks && g.goroutine == goroutine && g.copy.Value() != nil {
			b.t.Errorf("at the fetch of a block of level %d, block %d that the check got, %v of level %d, is still held, and it is not "+
				"above that block (ADR 0064 §6, §13 test 27)", level, i, g.ref, g.level)
			continue
		}
		if g.goroutine == goroutine && g.copy.Value() != nil {
			b.t.Errorf("at the next fetch of goroutine %d, the block %v that it got earlier is still held (ADR 0064 §5, §13 test "+
				"14)", goroutine, g.ref)
		}
	}
}

// gridTestGoroutine is the number of the calling goroutine.
func gridTestGoroutine() int {
	var buf [64]byte
	line := string(buf[:runtime.Stack(buf[:], false)])
	fields := strings.Fields(line)
	if len(fields) < 2 || fields[0] != "goroutine" {
		panic(fmt.Sprintf("runtime.Stack begins with %q", line))
	}
	n, err := strconv.Atoi(fields[1])
	if err != nil {
		panic(err)
	}
	return n
}

// gridTestAction is what one fetch does. A nil one is gridTestGood.
type gridTestAction func(ctx context.Context, b *gridTestBlocks, r block.Ref) ([]byte, error)

// gridTestScript holds the first k leaf fetches until all k are in progress.
// Then each does its action. A later leaf fetch returns good bytes. With nodes it
// holds fetches of nodes in the same way.
type gridTestScript struct {
	k int

	// full runs once, when k are held and before they are let go.
	full func()

	// caller is the action of the caller's goroutine. started are those of the
	// started goroutines, in the order in which they arrive, and rest is that of
	// all further ones.
	caller  gridTestAction
	started []gridTestAction
	rest    gridTestAction

	// node is the action of the first fetch of a node.
	node gridTestAction

	// nodes makes the script hold the fetches of nodes after the first one, in
	// place of those of leaves. begun is true after that first one.
	nodes bool
	begun bool

	arrived int
	others  int
	release chan struct{}
	once    sync.Once
}

// arrive gives f its action, and says whether f is the last that s waits for.
// b.mu is held.
func (b *gridTestBlocks) arrive(s *gridTestScript, f *gridTestFetch) (act gridTestAction, last bool) {
	if s == nil {
		return nil, false
	}
	if !f.leaf() && (!s.nodes || !s.begun) {
		act, s.node = s.node, nil
		s.begun = true
		return act, false
	}
	if f.leaf() && s.nodes {
		return nil, false
	}
	select {
	case <-s.release:
		return nil, false
	default:
	}
	if s.arrived >= s.k {
		return nil, false
	}
	s.arrived++
	f.held = true
	switch {
	case f.goroutine == b.caller:
		act = s.caller
	case s.others < len(s.started):
		act = s.started[s.others]
		s.others++
	default:
		act = s.rest
		s.others++
	}
	return act, s.arrived == s.k
}

func (s *gridTestScript) hold(t testing.TB, last bool) {
	if last {
		if s.full != nil {
			s.full()
		}
		s.once.Do(func() { close(s.release) })
		return
	}
	select {
	case <-s.release:
	case <-time.After(gridTestPatience):
		s.once.Do(func() {
			what := "leaf fetches in progress at once (ADR 0064 §5)"
			if s.nodes {
				what = "node fetches in progress at once (ADR 0064 §6)"
			}
			t.Errorf("after %v there are not %d %s", gridTestPatience, s.k, what)
			close(s.release)
		})
	}
}

// gridTestGood returns a fresh copy of the block.
func gridTestGood(ctx context.Context, b *gridTestBlocks, r block.Ref) ([]byte, error) {
	b.mu.Lock()
	p, ok := b.blocks[r]
	heeds := b.heeds
	b.mu.Unlock()
	if heeds && ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if !ok {
		return nil, &block.Error{Op: "fetch", Ref: r, Err: fmt.Errorf("%w: gone", block.ErrMissing)}
	}
	fresh := make([]byte, len(p))
	copy(fresh, p)
	return fresh, nil
}

// gridTestShort returns the block without its last byte.
func gridTestShort(ctx context.Context, b *gridTestBlocks, r block.Ref) ([]byte, error) {
	p, err := gridTestGood(ctx, b, r)
	if err != nil {
		return nil, err
	}
	return p[:len(p)-1], nil
}

// gridTestExit calls runtime.Goexit.
func gridTestExit(context.Context, *gridTestBlocks, block.Ref) ([]byte, error) {
	runtime.Goexit()
	return nil, nil
}

// gridTestCtxErr returns the error of the ctx that it was given.
func gridTestCtxErr(ctx context.Context, _ *gridTestBlocks, _ block.Ref) ([]byte, error) {
	return nil, ctx.Err()
}

func gridTestFail(err error) gridTestAction {
	return func(context.Context, *gridTestBlocks, block.Ref) ([]byte, error) {
		return nil, err
	}
}

func gridTestPanic(v any) gridTestAction {
	return func(context.Context, *gridTestBlocks, block.Ref) ([]byte, error) {
		panic(v)
	}
}

// gridTestCall calls f, and then returns good bytes.
func gridTestCall(f func()) gridTestAction {
	return func(ctx context.Context, b *gridTestBlocks, r block.Ref) ([]byte, error) {
		f()
		return gridTestGood(ctx, b, r)
	}
}

// gridTestAfter waits for the end of the ctx that it was given, and then does
// next. That ctx ends only after the first fault was recorded, so a fault of
// next is never the first (ADR 0064 §12).
func gridTestAfter(next gridTestAction) gridTestAction {
	return func(ctx context.Context, b *gridTestBlocks, r block.Ref) ([]byte, error) {
		select {
		case <-ctx.Done():
		case <-time.After(gridTestPatience):
			b.t.Errorf("after %v the ctx of a fetch has not ended, although another fetch failed or the caller's ctx ended (ADR "+
				"0064 §12)", gridTestPatience)
		}
		return next(ctx, b, r)
	}
}

// gridTestEnd is how a call of ReadAt ended.
type gridTestEnd string

const (
	gridTestReturned gridTestEnd = "returned"
	gridTestPanicked gridTestEnd = "panicked"
	gridTestExited   gridTestEnd = "called Goexit"
)

type gridTestOutcome struct {
	end   gridTestEnd
	err   error
	value any
}

// gridTestRead calls ReadAt in a new goroutine, and tells b its number. It
// checks that no fetch is in progress when ReadAt ends, and that every goroutine
// ends soon after (ADR 0064 §13).
func gridTestRead(t *testing.T, ctx context.Context, b *gridTestBlocks, trees *Trees, r Root, parts []Part) gridTestOutcome {
	t.Helper()
	before := runtime.NumGoroutine()
	type result struct {
		gridTestOutcome
		inProgress int
	}
	done := make(chan result, 1)
	go func() {
		o := result{gridTestOutcome: gridTestOutcome{end: gridTestExited}}
		defer func() {
			o.inProgress = b.inProgress()
			if o.end != gridTestReturned {
				if v := recover(); v != nil {
					o.end, o.value = gridTestPanicked, v
				}
			}
			done <- o
		}()
		b.setCaller(gridTestGoroutine())
		o.err = trees.ReadAt(ctx, r, parts)
		o.end = gridTestReturned
	}()

	var o result
	select {
	case o = <-done:
	case <-time.After(2 * gridTestPatience):
		t.Fatalf("ReadAt has not ended after %v (ADR 0064 §12)", 2*gridTestPatience)
	}
	if o.inProgress != 0 {
		t.Errorf("when ReadAt ended, %d fetches were in progress, want 0: the call waits for all workers (ADR 0064 §12)",
			o.inProgress)
	}
	deadline := time.Now().Add(gridTestPatience)
	for runtime.NumGoroutine() > before {
		if time.Now().After(deadline) {
			t.Errorf("%v after ReadAt there are %d goroutines, want the %d from before: none outlives the call (ADR 0064 §10)",
				gridTestPatience, runtime.NumGoroutine(), before)
			break
		}
		time.Sleep(time.Millisecond)
	}
	return o.gridTestOutcome
}
