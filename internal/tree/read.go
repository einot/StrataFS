package tree

import (
	"context"
	"errors"
	"sort"
	"sync"

	"strata/internal/block"
	"strata/internal/seal"
)

// leafWorkers is the most blocks that one call fetches at once: the leaves of a
// read, or the nodes of one level of a splice. It is a quarter of the block
// layer's slots, so one call leaves room for others (ADR 0064 §5, §6).
const leafWorkers = 8

// errGoexit is the failure of a call whose worker called runtime.Goexit. It is
// no fault of the bucket and not the end of a context, so it matches no other
// error (ADR 0064 §12).
var errGoexit = errors.New("a goroutine that fetched a block ended before its work")

// Blocks is what this package asks of the block layer. *block.Layer is one.
// Fetch returns either a *block.Error or, if the caller's ctx ended, the bare
// ctx.Err(). The two are told apart by type (ADR 0064 §10).
type Blocks interface {
	Name(k seal.Kind, plaintext []byte) (block.Ref, error)
	Fetch(ctx context.Context, r block.Ref) ([]byte, error)
}

var _ Blocks = (*block.Layer)(nil)

// Trees reads and changes the trees of one layout. It holds no state, so all its
// methods can run at the same time. No goroutine outlives the call that started
// it. Every block of a Root that a method is given must be in the bucket, except
// for next in Check (ADR 0064 §10).
type Trees struct {
	blocks Blocks
	layout Layout
}

// New returns ErrInvalid for a nil b and for the zero Layout.
func New(b Blocks, l Layout) (*Trees, error) {
	return newTrees(b, l, realGrid())
}

// newTrees is New with a copy of l whose numbers are g. It returns ErrInvalid
// also for a g that the format has no room for, or on which the levels of a tree
// would not end (ADR 0064 §13).
func newTrees(b Blocks, l Layout, g grid) (*Trees, error) {
	if b == nil || l.slot == 0 {
		return nil, ErrInvalid
	}
	if g.base < 1 || g.base > g.leafMax || g.leafMax > LeafEntries {
		return nil, ErrInvalid
	}
	if g.upperMax < 2 || g.upperMax > UpperEntries {
		return nil, ErrInvalid
	}
	// The level of a node is one byte.
	if g.depthMax < 1 || g.depthMax > 256 {
		return nil, ErrInvalid
	}
	l.grid = g
	return &Trees{blocks: b, layout: l}, nil
}

// Part is a piece of a file: the len(P) bytes at Off.
type Part struct {
	Off uint64
	P   []byte
}

// end is the offset after the part. It cannot wrap for a part that ReadAt has
// checked.
func (p Part) end() uint64 {
	return p.Off + uint64(len(p.P))
}

// cut is the piece of P for the bytes of the file from off to end, which p
// touches.
func (p Part) cut(off, end uint64) []byte {
	return p.P[max(off, p.Off)-p.Off : min(end, p.end())-p.Off]
}

// pieces are parts that ReadAt has checked, without the empty ones. So both
// their starts and their ends ascend strictly.
type pieces []Part

// touching is the pieces that hold a byte of the span bytes at off.
func (ps pieces) touching(off, span uint64) pieces {
	first := sort.Search(len(ps), func(i int) bool { return ps[i].end() > off })
	ps = ps[first:]
	after := sort.Search(len(ps), func(i int) bool { return ps[i].Off >= off+span })
	return ps[:after]
}

// zero clears what the pieces hold of the span bytes at off. A hole has to
// overwrite what was in P, which can be the bytes of another client.
func (ps pieces) zero(off, span uint64) {
	for _, p := range ps.touching(off, span) {
		clear(p.cut(off, off+span))
	}
}

// fill copies to the pieces what they hold of content, which is the file's bytes
// at off.
func (ps pieces) fill(off uint64, content []byte) {
	end := off + uint64(len(content))
	for _, p := range ps.touching(off, uint64(len(content))) {
		copy(p.cut(off, end), content[max(off, p.Off)-off:])
	}
}

// checkParts returns parts without the empty ones, and false if one of them
// breaks the contract of ReadAt. An empty part is checked too.
func checkParts(size uint64, parts []Part) (pieces, bool) {
	ps := make(pieces, 0, len(parts))
	var end uint64
	for _, p := range parts {
		// Off is compared with the size first, so the subtraction cannot wrap.
		if p.Off < end || p.Off > size || uint64(len(p.P)) > size-p.Off {
			return nil, false
		}
		end = p.end()
		if len(p.P) > 0 {
			ps = append(ps, p)
		}
	}
	return ps, true
}

// nodePlace is a node that a read needs, and where it is.
type nodePlace struct {
	name seal.Name
	off  uint64
	want Expect
}

// leafPlace is a leaf that a read needs, and where it is.
type leafPlace struct {
	name seal.Name
	off  uint64
	span uint64
}

// ReadAt fills every part, or returns an error. Each part, an empty one too, has
// Off at or after the end of the part before it, Off at most r.Size, and len(P)
// at most r.Size - Off. If not, it returns ErrInvalid before any fetch, and
// before it writes to any P. Without parts it only checks r.
//
// No two P may share memory, which it cannot check. After any error other than
// ErrInvalid the bytes of every P are undefined. When ReadAt returns, nothing
// writes to any P.
//
// An error of Fetch is returned as it is. A *MalformedError has the Ref of the
// block, and the zero Ref for the root. ctx ends the call only through Fetch, so
// a call that needs no block succeeds after ctx has ended (ADR 0064 §5, §12).
func (t *Trees) ReadAt(ctx context.Context, r Root, parts []Part) error {
	if err := t.layout.CheckRoot(r); err != nil {
		return err
	}
	ps, ok := checkParts(r.Size, parts)
	if !ok {
		return ErrInvalid
	}
	if len(ps) == 0 {
		return nil
	}

	if r.Name == (seal.Name{}) {
		if t.layout.inline && r.Size <= InlineSize {
			ps.fill(0, r.Inline[:r.Size])
		} else {
			ps.zero(0, r.Size)
		}
		return nil
	}
	if r.Depth == 0 {
		return t.readLeaf(ctx, leafPlace{name: r.Name, span: r.Size}, ps)
	}
	leaves, err := t.findLeaves(ctx, r, ps)
	if err != nil {
		return err
	}
	return t.readLeaves(ctx, leaves, ps)
}

// findLeaves returns the leaves that ps touch, in the order of the file, and
// clears the holes on its way. It goes level by level, so a fault at a higher
// level is found before one at a lower level, and no leaf is fetched if a node
// has a fault (ADR 0064 §5). It ends whatever the bucket holds, since each level
// is one below the last.
func (t *Trees) findLeaves(ctx context.Context, r Root, ps pieces) ([]leafPlace, error) {
	nodes := []nodePlace{{
		name: r.Name,
		want: Expect{Level: int(r.Depth) - 1, Span: r.Size, Last: true, Top: true},
	}}
	var leaves []leafPlace
	for len(nodes) > 0 {
		var below []nodePlace
		for _, n := range nodes {
			var err error
			below, leaves, err = t.readNode(ctx, n, ps, below, leaves)
			if err != nil {
				return nil, err
			}
		}
		nodes = below
	}
	return leaves, nil
}

// fetchNode fetches the node with the given name and checks it by want. An error
// of Fetch is returned as it is, and a *MalformedError has the Ref of the node
// (ADR 0064 §12). After an error nothing holds the plaintext.
func (t *Trees) fetchNode(ctx context.Context, name seal.Name, want Expect) (Node, error) {
	ref := block.Ref{Kind: seal.KindIndirect, Name: name}
	plaintext, err := t.blocks.Fetch(ctx, ref)
	if err != nil {
		return Node{}, err
	}
	node, err := t.layout.DecodeNode(plaintext, want)
	if err != nil {
		// DecodeNode made this error for this call alone, so it can be changed.
		var m *MalformedError
		if errors.As(err, &m) {
			m.Ref = ref
		}
		return Node{}, err
	}
	return node, nil
}

// readNode fetches one node, clears its holes, and adds the children that ps
// touch to below or to leaves. It is a function of its own so that the plaintext
// is let go of before the next fetch: a read that waits holds no node (ADR 0064
// §5). What it adds are copies.
func (t *Trees) readNode(ctx context.Context, n nodePlace, ps pieces, below []nodePlace, leaves []leafPlace) ([]nodePlace, []leafPlace, error) {
	node, err := t.fetchNode(ctx, n.name, n.want)
	if err != nil {
		return nil, nil, err
	}

	off := n.off
	for i := range node.Len() {
		e := node.Entry(i)
		switch {
		case len(ps.touching(off, e.Span)) == 0:
		case e.Hole():
			ps.zero(off, e.Span)
		case n.want.Level > 0:
			below = append(below, nodePlace{
				name: e.Name,
				off:  off,
				want: Expect{
					Level: n.want.Level - 1,
					Span:  e.Span,
					Last:  n.want.Last && i == node.Len()-1,
					Child: e.Child,
				},
			})
		default:
			leaves = append(leaves, leafPlace{name: e.Name, off: off, span: e.Span})
		}
		off += e.Span
	}
	return below, leaves, nil
}

// readLeaf fetches one leaf and copies from it into every piece that touches it.
// It is a function of its own for the reason that readNode is.
func (t *Trees) readLeaf(ctx context.Context, l leafPlace, ps pieces) error {
	ref := block.Ref{Kind: t.layout.leaf, Name: l.name}
	plaintext, err := t.blocks.Fetch(ctx, ref)
	if err != nil {
		return err
	}
	if uint64(len(plaintext)) != l.span {
		return &MalformedError{Ref: ref, Rule: RuleLeaf}
	}
	ps.fill(l.off, plaintext)
	return nil
}

// readLeaves reads the leaves, at most leafWorkers at once.
func (t *Trees) readLeaves(ctx context.Context, leaves []leafPlace, ps pieces) error {
	return Each(ctx, len(leaves), func(ctx context.Context, i int) error {
		return t.readLeaf(ctx, leaves[i], ps)
	})
}

// Each calls do once for each i from 0 to n-1, and returns nil if they all do.
// It has min(n, 8) workers, which take the i in ascending order, so do must be
// safe for that many calls at once. The caller's goroutine is one of the workers,
// so an n of 1 starts no goroutine. n must not be negative.
//
// No goroutine that Each started outlives it, whether it returns or panics. So it
// waits for every call of do that has begun, also after a failure.
//
// The first error in time ends the work: no further i is taken, the ctx that the
// running calls were given is cancelled, and Each returns that error as it is.
// Later errors are dropped, and some i may never have been done.
//
// Each does not look at ctx itself. A ctx that ends stops the work only if do
// returns an error for it, so if do needs no ctx, Each succeeds after ctx has
// ended. Unless n is 1, the ctx of do is also cancelled when Each returns.
//
// A panic in do stops the others in the same way, and goes on in the caller's
// goroutine with the same value once they have ended. It comes before any error.
// If do calls runtime.Goexit in a goroutine that Each started, that is an error;
// in the caller's own goroutine it goes on after the wait (ADR 0064 §5, §12; ADR
// 0066 §11).
func Each(ctx context.Context, n int, do func(ctx context.Context, i int) error) error {
	switch n {
	case 0:
		return nil
	case 1:
		return do(ctx, 0)
	}

	shared, cancel := context.WithCancel(ctx)
	// This runs after the wait in work, so it cancels no fetch that is good.
	defer cancel()
	c := &crew{
		count:  n,
		do:     func(i int) error { return do(shared, i) },
		cancel: cancel,
	}
	for range min(n, leafWorkers) - 1 {
		c.wg.Add(1)
		go c.workStarted()
	}
	c.work()

	// Every other worker has ended, so nothing else uses c now. A panic comes
	// before an error, since it is a fault of strata (ADR 0064 §12).
	if c.panicked {
		panic(c.panicValue)
	}
	return c.err
}

// crew is the workers of one Each, and what they tell each other. It is never
// started twice.
type crew struct {
	count  int             // the blocks
	do     func(int) error // does one block; called without mu
	cancel context.CancelFunc
	wg     sync.WaitGroup // the started goroutines

	// mu guards the fields below. It is held for no fetch, no copy and no
	// cancel.
	mu   sync.Mutex
	next int // the block to take next

	// stopped says that no more blocks are to be taken. To cancel the context is
	// not enough, since the block layer returns a cached block also after that.
	// To look at the context instead would be wrong: a worker could then end
	// without a record, and the call would return nil for blocks that nobody
	// fetched (ADR 0064 §12).
	//
	// It and the three fields below need no state machine, by exemption E17 (ADR
	// 0064 §10): they are only ever set, so no event is illegal.
	stopped bool

	err        error // the first failure
	panicked   bool  // a started goroutine panicked
	panicValue any   // the value of the first such panic
}

// take returns the next block, or false if there is none to take. The look at
// stopped and the take are one step, so nothing is taken after a record.
func (c *crew) take() (int, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.stopped || c.next == c.count {
		return 0, false
	}
	i := c.next
	c.next++
	return i, true
}

// stop makes the other workers end. The record comes before the cancel, here and
// in the two methods below. Otherwise a fetch that the cancel ended could be
// recorded first, and hide the failure that was the cause.
func (c *crew) stop() {
	c.mu.Lock()
	c.stopped = true
	c.mu.Unlock()
	c.cancel()
}

// fail records err, if it is the first failure, and stops the others.
func (c *crew) fail(err error) {
	c.mu.Lock()
	if c.err == nil {
		c.err = err
	}
	c.stopped = true
	c.mu.Unlock()
	c.cancel()
}

// failPanic records the value of a panic, if it is the first, and stops the
// others.
func (c *crew) failPanic(v any) {
	c.mu.Lock()
	if !c.panicked {
		c.panicked, c.panicValue = true, v
	}
	c.stopped = true
	c.mu.Unlock()
	c.cancel()
}

// loop does blocks until there is none to take, or one fails.
func (c *crew) loop() {
	for {
		i, ok := c.take()
		if !ok {
			return
		}
		if err := c.do(i); err != nil {
			c.fail(err)
			return
		}
	}
}

// workStarted is the worker of a started goroutine. A panic here would end
// strata, so it is carried to the caller's goroutine. A Goexit would leave a
// block undone without a word, so it becomes a failure (ADR 0064 §12).
func (c *crew) workStarted() {
	// Deferred first, so it runs last: the caller reads the records after it.
	defer c.wg.Done()
	finished := false
	defer func() {
		if v := recover(); v != nil {
			c.failPanic(v)
		} else if !finished {
			c.fail(errGoexit)
		}
	}()
	c.loop()
	finished = true
}

// work is the worker of the caller's goroutine, and returns after all the others
// have ended. It does not recover: a panic or a Goexit of the caller's own
// goroutine is the caller's, and goes on unchanged after the wait (ADR 0064
// §12).
func (c *crew) work() {
	finished := false
	defer func() {
		// If the loop did finish, the others can still be in a good fetch, and
		// must not be cancelled.
		if !finished {
			c.stop()
		}
		c.wg.Wait()
	}()
	c.loop()
	finished = true
}
