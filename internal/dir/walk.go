package dir

import (
	"context"
	"errors"

	"strata/internal/block"
	"strata/internal/seal"
)

// Item is one thing that Walk meets.
type Item struct {
	Ref     block.Ref // the zero Ref for an inline directory
	Level   int       // 0 for a leaf
	Range   Range     // the range of the block, and Whole for an inline directory
	Sum     Sum       // what the parent or the root says; from the root, Nodes is 0
	Entries []Entry   // of a leaf or an inline directory, when its item comes again
	Err     error     // what is wrong with the block or the entries; see Walk
}

// Walk calls visit for each block, in ascending order, a node before what is below
// it. An empty directory gives no item, and Walk returns nil, also if ctx has
// ended.
//
// Each item comes first without its content. If descend is false, the block is not
// fetched and nothing below it is given. If it is true, what is below a node
// follows, and a leaf is fetched and comes again with Entries. When an item comes
// again, descend is not looked at. The names in Entries share one copy of the text
// of their leaf.
//
// An inline directory gives an item as a leaf does, with the zero Ref: first
// without Entries, and then with them or with Err. Nothing is fetched for it.
//
// A block that cannot be read, or that breaks a rule of ADR 0066 §9, comes again
// with Err and without Entries. RuleHash is judged for every entry, and a leaf with
// a wrong name is bad as a whole. Err is the *block.Error of Fetch, or a
// *MalformedError with the Ref of the item. If visit then returns nil, the walk
// goes on after the range of the block.
//
// Walk returns the *MalformedError of a root that CheckRoot refuses, before any
// item. An error of visit ends the walk and is returned as it is. So is
// block.ErrClosed, in the *block.Error of Fetch: it says nothing about the block,
// so it is never given to visit. ctx is looked at directly before each call of
// visit. If it has ended, visit is not called and the bare ctx.Err() is returned
// (ADR 0066 §11, ADR 0064 §11).
//
// A mark is incomplete after any item with Err set, and after any error that Walk
// returned. Nothing may be deleted on its word.
func (d *Dirs) Walk(ctx context.Context, r Root, visit func(Item) (descend bool, err error)) error {
	if err := checkRoot(r, d.limits); err != nil {
		return err
	}
	if r.Size == 0 {
		return nil
	}

	w := &walk{dirs: d, ctx: ctx, visit: visit}
	name, want := r.top()
	if name == (seal.Name{}) {
		return w.inline(r, want)
	}
	return w.block(name, want)
}

// walk holds the arguments of one call of Walk. Its fields never change.
type walk struct {
	dirs  *Dirs
	ctx   context.Context
	visit func(Item) (bool, error)
}

// give calls visit, unless ctx has ended. No other code looks at ctx or calls
// visit. The look is needed because the block layer returns a cached block also
// after ctx has ended, so a walk over cached blocks would not stop (ADR 0064 §11).
func (w *walk) give(it Item) (bool, error) {
	if err := w.ctx.Err(); err != nil {
		return false, err
	}
	return w.visit(it)
}

// again gives an item for the second time, with its entries or with err, if that is
// about the block. Any other err ends the walk.
func (w *walk) again(it Item, entries []Entry, err error) error {
	if err != nil {
		if !isDamage(err) {
			return err
		}
		it.Err = err
	} else {
		it.Entries = entries
	}
	_, err = w.give(it)
	return err
}

// inline gives the item of an inline directory, whose entries are in the root r.
func (w *walk) inline(r Root, want Expect) error {
	it := Item{Range: want.Range, Sum: want.Sum}
	descend, err := w.give(it)
	if err != nil || !descend {
		return err
	}
	entries, err := r.inline()
	if err == nil {
		err = w.dirs.judgeHashes(it.Ref, entries)
	}
	return w.again(it, entries, err)
}

// block gives the item of the block with the given name, and then what is in it or
// below it.
//
// There is one call for each level, and the level goes down by one at each step,
// so the bucket cannot make the stack grow. When a call returns, its block is let
// go of. So at each fetch only the nodes above are held (ADR 0066 §9).
func (w *walk) block(name seal.Name, want Expect) error {
	it := Item{Ref: leafRef(name), Level: want.Level, Range: want.Range, Sum: want.Sum}
	if want.Level > 0 {
		it.Ref = nodeRef(name)
	}
	descend, err := w.give(it)
	if err != nil || !descend {
		return err
	}

	if want.Level == 0 {
		entries, err := w.dirs.fetchLeaf(w.ctx, name, want)
		if err == nil {
			err = w.dirs.judgeHashes(it.Ref, entries)
		}
		return w.again(it, entries, err)
	}

	children, err := w.dirs.fetchNode(w.ctx, name, want)
	if err != nil {
		return w.again(it, nil, err)
	}
	for _, c := range children {
		if err := w.block(c.Name, want.below(c)); err != nil {
			return err
		}
	}
	return nil
}

// isDamage reports whether an error is about a block, and so for the visitor. Any
// other error ends the walk: the layer is closed, ctx has ended, or strata has a
// fault of its own. A block of a version that this release does not know is for the
// visitor too, though it is not damage (ADR 0067 §3).
//
// The type decides. errors.Is with an error of context would be wrong, because a
// timeout of the store matches context.DeadlineExceeded while ctx is alive, and a
// walk that took it for the end of ctx would hide the fault (ADR 0064 §11).
func isDamage(err error) bool {
	switch e := err.(type) {
	case *block.Error:
		return !errors.Is(e, block.ErrClosed)
	case *MalformedError:
		return true
	}
	return false
}
