package tree

import (
	"context"
	"errors"

	"strata/internal/block"
	"strata/internal/seal"
)

// Item is one thing that Walk meets.
type Item struct {
	Off, Span uint64
	Node      bool      // a node; if false, a leaf or a hole
	Level     int       // a node's level; 0 for a leaf or a hole
	Ref       block.Ref // the zero Ref for a hole
	Child     Shape     // what the entry says of a node; for the top node only Used, from the root
	Err       error     // what is wrong with the node; see Walk
}

// Walk calls visit for each node, leaf and hole of the tree that ends after
// from, in the order of the file. A node comes before what is under it. A leaf
// is never fetched: its name comes from its parent. Two holes can be adjacent,
// if they are from two nodes. An empty file and an inline file give no item, and
// a file that is one chunk or one hole gives one. An item can begin before from,
// and its Off and Span are never cut to it.
//
// If descend is false for a node, the node is not fetched, and nothing under it
// is given. For a leaf, a hole and an item with Err set, descend has no effect.
//
// A node that cannot be read, or that breaks a rule of ADR 0064 §8, comes twice:
// first with Err nil, as every node, and then with Err set and nothing else
// changed. Err is the *block.Error of Fetch, or a *MalformedError with the Ref of
// the node. If visit then returns nil, the walk goes on after the node. If the
// used of the root is not that of the top node, the top item comes again after
// all others, with RuleRootUsed and the zero Ref in the error.
//
// Walk returns the *MalformedError of a root that CheckRoot refuses, before any
// item. An error of visit ends the walk and is returned as it is. So is
// block.ErrClosed, in the *block.Error of Fetch: it says nothing about the block,
// so it is never given to visit. ctx is looked at directly before each call of
// visit. If it has ended, visit is not called and the bare ctx.Err() is
// returned. So a walk without an item returns nil also then.
//
// A mark is incomplete after any item with Err set, and after any error that
// Walk returned. Nothing may be deleted on its word.
//
// A tree in the bucket can name one block at any number of places, so the time
// has no bound. A user that must end, or that visits a name once, skips what it
// has seen by the key of ADR 0064 §11. The name alone is not enough.
func (t *Trees) Walk(ctx context.Context, r Root, from uint64, visit func(Item) (descend bool, err error)) error {
	if err := t.layout.CheckRoot(r); err != nil {
		return err
	}
	// The first condition also holds for every empty file.
	if from >= r.Size || (t.layout.inline && r.Size <= InlineSize) {
		return nil
	}

	w := &walk{trees: t, ctx: ctx, from: from, visit: visit}
	it := Item{Span: r.Size}
	switch {
	case r.Name == (seal.Name{}):
		_, err := w.give(it)
		return err
	case r.Depth == 0:
		it.Ref = block.Ref{Kind: t.layout.leaf, Name: r.Name}
		_, err := w.give(it)
		return err
	}
	it.Node = true
	it.Level = int(r.Depth) - 1
	it.Ref = block.Ref{Kind: seal.KindIndirect, Name: r.Name}
	it.Child = Shape{Used: r.Used}
	return w.node(it, true, true)
}

// walk holds the arguments of one call of Walk. Its fields never change.
type walk struct {
	trees *Trees
	ctx   context.Context
	from  uint64
	visit func(Item) (bool, error)
}

// give calls visit, unless ctx has ended. No other code looks at ctx or calls
// visit. The look is needed because the block layer returns a cached node also
// after ctx has ended, so a walk over cached nodes would not stop. An item that
// is given again is no exception: after ctx has ended, nobody waits for the
// damage (ADR 0064 §11).
func (w *walk) give(it Item) (bool, error) {
	if err := w.ctx.Err(); err != nil {
		return false, err
	}
	return w.visit(it)
}

// node gives the node it and then what is under it. last says that it reaches the
// end of the file, and top that it has no parent.
//
// There is one call for each level, and the level goes down by one at each step,
// so the bucket cannot make the stack grow. When a call returns, its node is let
// go of. So at each fetch only the nodes above are held (ADR 0064 §11).
func (w *walk) node(it Item, last, top bool) error {
	descend, err := w.give(it)
	if err != nil {
		return err
	}
	if !descend {
		return nil
	}

	// For a top node, DecodeNode does not look at Child.
	node, err := w.trees.fetchNode(w.ctx, it.Ref.Name, Expect{
		Level: it.Level,
		Span:  it.Span,
		Last:  last,
		Top:   top,
		Child: it.Child,
	})
	if err != nil {
		if !isDamage(err) {
			return err
		}
		it.Err = err
		_, err = w.give(it)
		return err
	}

	off := it.Off
	for i := range node.Len() {
		e := node.Entry(i)
		// The item is not cut to from: a user knows what it has seen by the
		// whole span, and a part of a leaf has no name.
		item := Item{Off: off, Span: e.Span}
		off += e.Span
		if off <= w.from {
			continue
		}
		switch {
		case e.Hole():
			_, err = w.give(item)
		case it.Level == 0:
			item.Ref = block.Ref{Kind: w.trees.layout.leaf, Name: e.Name}
			_, err = w.give(item)
		default:
			item.Node = true
			item.Level = it.Level - 1
			item.Ref = block.Ref{Kind: seal.KindIndirect, Name: e.Name}
			item.Child = e.Child
			err = w.node(item, last && i == node.Len()-1, false)
		}
		if err != nil {
			return err
		}
	}

	// DecodeNode compares every other node with its entry. The top node has
	// none, so a false count in the inode is found only here. The Ref in the
	// error is zero, since the root is what is wrong (ADR 0064 §12).
	if top && node.Shape().Used != it.Child.Used {
		it.Err = &MalformedError{Rule: RuleRootUsed}
		_, err = w.give(it)
		return err
	}
	return nil
}

// isDamage reports whether an error of fetchNode is about the node, and so for
// the visitor. Any other error ends the walk: the layer is closed, or ctx has
// ended. A node of a version that this release does not know is for the visitor
// too, though it is not damage (ADR 0067 §3).
//
// The type decides. errors.Is with an error of context would be wrong, because a
// timeout of the store matches context.DeadlineExceeded while ctx is alive, and
// a walk that took it for the end of ctx would hide the fault (ADR 0064 §11).
func isDamage(err error) bool {
	switch e := err.(type) {
	case *block.Error:
		return !errors.Is(e, block.ErrClosed)
	case *MalformedError:
		return true
	}
	return false
}
