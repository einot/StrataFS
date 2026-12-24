package dir

// The check of a new directory against the old one and the changes. It is written
// from ADR 0066 §11 and not from the splice, and shares no code with it but the
// codec and the fetch of one block, so that one fault is not in both. It knows
// nothing of cells: the decoder judges the shape of each new node.
//
// It reads both trees as two lists of entries, and goes through them together.
// What the old list must hold next is an entry, or a block without a change in it.
// Such a block is not opened if the new tree has it too. All else is opened until
// two entries can be compared.
//
// Where something cannot be, the answer is ErrMismatch: a save that is refused
// loses nothing, and one that is wrongly let through loses names.

import (
	"context"

	"strata/internal/block"
	"strata/internal/seal"
	"strata/internal/tree"
)

// Check returns ErrMismatch unless next, with blocks, is old after the changes. It
// shares no code with Splice but the codec. It changes nothing, and must run
// before the first Store of a block, and before anything names next.
//
// It judges next before anything else, then the old root, then the changes, then
// whether a Ref is in blocks twice. All that comes before any fetch.
//
// The errors say whom to blame:
//   - ErrMismatch: strata. The new tree or the list is wrong, or the old directory
//     does not hold what a change says that it replaces.
//   - ErrInvalid: the caller. The changes break the contract of Splice.
//   - A *MalformedError: the bucket. The old root, or an old block, breaks a rule
//     of ADR 0066 §9. It has the zero Ref for the root.
//   - Any other error is that of Fetch or Name, as it is.
//
// If next and blocks are right, it fetches only blocks that Splice fetched too. So
// a lost block that no change needs does not stop a sound tree. If they are wrong,
// it can fetch another block of the old tree before it finds the fault. If that one
// is lost, its error comes in place of ErrMismatch. ctx acts only through Fetch.
func (d *Dirs) Check(ctx context.Context, old Root, changes []Change, next Root, blocks []tree.Block) error {
	// The error of checkRoot would blame the bucket for a root that strata made.
	if checkRoot(next, d.limits) != nil {
		return ErrMismatch
	}
	if err := checkRoot(old, d.limits); err != nil {
		return err
	}
	if !d.checkChanges(changes) {
		return ErrInvalid
	}

	list := make(map[block.Ref][]byte, len(blocks))
	for _, b := range blocks {
		if _, ok := list[b.Ref]; ok {
			return ErrMismatch
		}
		list[b.Ref] = b.Plaintext
	}

	c := &check{dirs: d, ctx: ctx, changes: changes, list: list}
	var err error
	if c.next, err = newCheckCursor(next); err != nil {
		return ErrMismatch
	}
	if c.old, err = newCheckCursor(old); err != nil {
		return err
	}
	return c.run()
}

// checkChanges reports whether the changes keep the contract that Splice has for
// them (ADR 0066 §11, step 1).
func (d *Dirs) checkChanges(changes []Change) bool {
	last := uint64(0) // no entry has the cookie 0
	for _, c := range changes {
		if c.Cookie <= last || c.Old == c.New {
			return false
		}
		last = c.Cookie
		for _, e := range [...]Entry{c.Old, c.New} {
			if e == (Entry{}) {
				continue
			}
			// judgeEntry leaves the length of the name to its caller.
			if e.Cookie != c.Cookie || len(e.Name) == 0 || len(e.Name) > maxName {
				return false
			}
			if _, rule := judgeEntry(nil, 0, e, Whole()); rule != 0 {
				return false
			}
			if d.hasher.DirHash(e.Name) != hashOf(e.Cookie) {
				return false
			}
		}
	}
	return len(changes) > 0
}

// checkItem is the next thing of a tree: a block that is not opened, or an entry
// of a leaf that is. The zero checkItem is the end of the tree.
type checkItem struct {
	name  seal.Name // of a block, and the zero name for an entry
	want  Expect    // of a block
	entry Entry
}

func (it checkItem) isBlock() bool {
	return it.name != (seal.Name{})
}

// canHold reports whether the entry e, which can be the zero Entry, may be in the
// block it.
func (it checkItem) canHold(e Entry) bool {
	return e != (Entry{}) && it.want.Range.Contains(e.Cookie)
}

// ref is the reference of the block it.
func (it checkItem) ref() block.Ref {
	if it.want.Level == 0 {
		return leafRef(it.name)
	}
	return nodeRef(it.name)
}

// checkFrame is an opened block, and the child or entry that its cursor has
// reached. For the entries of an inline directory the name is zero.
type checkFrame struct {
	name     seal.Name
	want     Expect
	children []Child
	entries  []Entry
	index    int
}

// plaintext makes the bytes of the block again. An encoder gives back the bytes
// that its decoder accepted.
func (f *checkFrame) plaintext(l limits) ([]byte, error) {
	if f.want.Level == 0 {
		return encodeLeaf(f.want.Range, f.entries, l)
	}
	return encodeNode(f.want.Level, f.want.Range, f.want.Top, f.children, l)
}

// checkCursor goes through one tree in ascending order. It opens nothing by
// itself.
type checkCursor struct {
	top  checkItem    // the top block, until the cursor has passed it
	path []checkFrame // the opened blocks, from the top
}

// newCheckCursor is the cursor at the start of the directory r, whose root is
// judged.
func newCheckCursor(r Root) (checkCursor, error) {
	if r.Name == (seal.Name{}) {
		entries, err := r.inline()
		if err != nil {
			return checkCursor{}, err
		}
		return checkCursor{path: []checkFrame{{entries: entries}}}, nil
	}
	name, want := r.top()
	return checkCursor{top: checkItem{name: name, want: want}}, nil
}

// item returns what the cursor is at. It lets go of each block that has nothing
// more.
func (c *checkCursor) item() checkItem {
	for len(c.path) > 0 {
		f := &c.path[len(c.path)-1]
		if f.index < len(f.entries) {
			return checkItem{entry: f.entries[f.index]}
		}
		if f.index < len(f.children) {
			child := f.children[f.index]
			return checkItem{name: child.Name, want: f.want.below(child)}
		}
		// Without this the array would still hold the content.
		*f = checkFrame{}
		c.path = c.path[:len(c.path)-1]
	}
	return c.top
}

// pass moves the cursor beyond what item has just returned.
func (c *checkCursor) pass() {
	if len(c.path) == 0 {
		c.top = checkItem{}
		return
	}
	c.path[len(c.path)-1].index++
}

// open goes into the block that item has just returned.
func (c *checkCursor) open(f checkFrame) {
	c.pass()
	c.path = append(c.path, f)
}

// opened returns the opened block that has the name and the level of it, and nil
// if there is none.
func (c *checkCursor) opened(it checkItem) *checkFrame {
	for i := range c.path {
		if f := &c.path[i]; f.name == it.name && f.want.Level == it.want.Level {
			return f
		}
	}
	return nil
}

// check is one call of Check.
type check struct {
	dirs    *Dirs
	ctx     context.Context
	changes []Change             // those that were not met yet
	list    map[block.Ref][]byte // the new blocks that were not opened yet
	old     checkCursor
	next    checkCursor
}

// run goes through both trees side by side. Each turn passes something, or opens
// a block and so goes a level down. So it ends.
func (c *check) run() error {
	for {
		o, err := c.expected()
		if err != nil {
			return err
		}
		n := c.next.item()

		switch {
		case n.isBlock() && o.isBlock():
			err = c.meet(n, o)
		case n.isBlock():
			// Every block holds an entry, so there is none at the end of the old list.
			if !n.canHold(o.entry) {
				return ErrMismatch
			}
			err = c.openNew(n)
		case o.isBlock():
			// The new leaf goes on with what is in the old block, so Splice had to
			// read that block. The range is compared first, so that the bucket is not
			// asked for the sake of a fault of strata.
			if !o.canHold(n.entry) {
				return ErrMismatch
			}
			err = c.openOld(o)
		case n.entry != o.entry:
			return ErrMismatch
		case n.entry == (Entry{}):
			// Both have ended, and expected has met every change before that. A block
			// that is left in the list is one that the new tree does not need.
			if len(c.list) != 0 {
				return ErrMismatch
			}
			return nil
		default:
			c.next.pass()
			c.passOld(o.entry.Cookie)
		}
		if err != nil {
			return err
		}
	}
}

// expected returns what the new tree must hold next: the next thing of the old
// one, after the changes. A block that it returns has no change in its range. One
// that has a change is opened here, as Splice had to read it on its way.
func (c *check) expected() (checkItem, error) {
	for {
		o := c.old.item()
		if len(c.changes) == 0 {
			return o, nil
		}
		change := c.changes[0]
		switch {
		case o.isBlock():
			if hashOf(change.Cookie) > o.want.Range.last() {
				return o, nil
			}
			if o.want.Range.Contains(change.Cookie) {
				if err := c.openOld(o); err != nil {
					return checkItem{}, err
				}
				continue
			}
		case o.entry != (Entry{}):
			if change.Cookie > o.entry.Cookie {
				return o, nil
			}
		}

		// The change comes next. It is for the entry with its cookie, or it is at a
		// place where the old directory has nothing.
		var held Entry
		if o.entry.Cookie == change.Cookie {
			held = o.entry
		}
		if held != change.Old {
			return checkItem{}, ErrMismatch
		}
		if change.New != (Entry{}) {
			return checkItem{entry: change.New}, nil
		}
		c.passOld(change.Cookie)
	}
}

// passOld moves beyond the change and the old entry that have the cookie. There is
// one of them at least, and each is the next one.
func (c *check) passOld(cookie uint64) {
	if c.old.item().entry.Cookie == cookie {
		c.old.pass()
	}
	if len(c.changes) > 0 && c.changes[0].Cookie == cookie {
		c.changes = c.changes[1:]
	}
}

// meet handles two blocks that are both not opened. o has no change in its range.
//
// If they are not the same block, the one of the higher level is opened, and the
// new one if the levels are equal. The new tree cannot have o then, or else n would
// be o or would lie above it. So if o has to be opened later, Splice had to read
// it. To open both at once could fetch a block that only moved to another parent.
func (c *check) meet(n, o checkItem) error {
	// Both hold the next entry, and two ranges that share a hash lie one in the other.
	if !n.want.Range.holds(o.want.Range) && !o.want.Range.holds(n.want.Range) {
		return ErrMismatch
	}
	if isSameBlock(n, o) {
		c.next.pass()
		c.old.pass()
		return nil
	}
	if n.want.Level >= o.want.Level {
		return c.openNew(n)
	}
	return c.openOld(o)
}

// isSameBlock reports whether the new tree has kept the old block o as n, by points
// 1 and 2 of ADR 0066 §11. expected has made sure of point 3, that no change is in
// the range of o.
//
// The rest of a longer range is not judged here. What the old tree has there, after
// the changes, comes next, and n is passed then. So anything there is a mismatch.
func isSameBlock(n, o checkItem) bool {
	sum := n.want.Sum
	if n.want.Top {
		// The root does not give the number of children.
		sum.Nodes = o.want.Sum.Nodes
	}
	if n.name != o.name || n.want.Level != o.want.Level || sum != o.want.Sum {
		return false
	}
	if n.want.Range == o.want.Range {
		return true
	}
	// A node with one child names the child's range, which would have to grow too.
	return n.want.Range.holds(o.want.Range) && (o.want.Level == 0 || o.want.Sum.Nodes >= 2)
}

// openOld fetches the old block o, where the cursor is.
func (c *check) openOld(o checkItem) error {
	f := checkFrame{name: o.name, want: o.want}
	var err error
	if o.want.Level == 0 {
		f.entries, err = c.dirs.fetchLeaf(c.ctx, o.name, o.want)
	} else {
		f.children, err = c.dirs.fetchNode(c.ctx, o.name, o.want)
	}
	if err != nil {
		return err
	}
	c.old.open(f)
	return nil
}

// openNew opens the new block n, where the cursor is. It is never fetched.
//
// A block that is not in the list can only be an old one that is open now. That is
// so if a change was added to the empty half of a full block. The other half then
// has all that the block had, so it has the same bytes and is not stored again.
func (c *check) openNew(n checkItem) error {
	ref := n.ref()
	plaintext, isListed := c.list[ref]
	if isListed {
		delete(c.list, ref)
	} else {
		f := c.old.opened(n)
		if f == nil {
			return ErrMismatch
		}
		var err error
		if plaintext, err = f.plaintext(c.dirs.limits); err != nil {
			return ErrMismatch
		}
	}

	// The decoder judges the block by what its new parent or the new root says.
	f := checkFrame{name: n.name, want: n.want}
	var err error
	if n.want.Level == 0 {
		f.entries, err = decodeLeaf(plaintext, n.want, c.dirs.limits)
	} else {
		f.children, err = decodeNode(plaintext, n.want, c.dirs.limits)
	}
	if err != nil {
		return ErrMismatch
	}
	if isListed {
		// This comes after the decoder, because the block layer refuses to name a
		// block that is too long, and its error would hide the ErrMismatch.
		named, err := c.dirs.blocks.Name(ref.Kind, plaintext)
		if err != nil {
			return err
		}
		if named != ref {
			return ErrMismatch
		}
	}
	c.next.open(f)
	return nil
}
