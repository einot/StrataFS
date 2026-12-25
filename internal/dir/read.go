package dir

import (
	"context"
	"errors"
	"sort"
	"strings"

	"strata/internal/block"
	"strata/internal/seal"
)

// leafRef and nodeRef are the references of a leaf and of a node (ADR 0066 §2).
func leafRef(name seal.Name) block.Ref {
	return block.Ref{Kind: seal.KindDirent, Name: name}
}

func nodeRef(name seal.Name) block.Ref {
	return block.Ref{Kind: seal.KindIndirect, Name: name}
}

// fetchLeaf and fetchNode fetch one block, and decode it by want. An error of Fetch
// passes unchanged. A block that breaks a rule gives a *MalformedError with its Ref.
//
// Neither judges RuleHash. ErrInvalid would mean that strata made want wrongly
// from what it had judged, so it is passed on and is no damage. When they return,
// nothing holds the plaintext.
func (d *Dirs) fetchLeaf(ctx context.Context, name seal.Name, want Expect) ([]Entry, error) {
	ref := leafRef(name)
	plaintext, err := d.blocks.Fetch(ctx, ref)
	if err != nil {
		return nil, err
	}
	entries, err := decodeLeaf(plaintext, want, d.limits)
	if err != nil {
		return nil, withRef(err, ref)
	}
	return entries, nil
}

func (d *Dirs) fetchNode(ctx context.Context, name seal.Name, want Expect) ([]Child, error) {
	ref := nodeRef(name)
	plaintext, err := d.blocks.Fetch(ctx, ref)
	if err != nil {
		return nil, err
	}
	children, err := decodeNode(plaintext, want, d.limits)
	if err != nil {
		return nil, withRef(err, ref)
	}
	return children, nil
}

// withRef puts ref into an error of a decoder, if it is about the block. The
// decoder made that error for this call alone, so it can be changed.
func withRef(err error, ref block.Ref) error {
	var m *MalformedError
	if errors.As(err, &m) {
		m.Ref = ref
	}
	return err
}

// top is the top block of a root that has one, and what the root says of it. The
// root must have been judged.
func (r Root) top() (seal.Name, Expect) {
	return r.Name, Expect{
		Level: int(r.Depth),
		Range: Whole(),
		Top:   true,
		Sum:   Sum{Bytes: r.Size, Count: r.Count},
	}
}

// below is what a node that was read by w says of its child c.
func (w Expect) below(c Child) Expect {
	return Expect{Level: w.Level - 1, Range: c.Range, Sum: c.Sum}
}

// inline returns the entries of an empty or an inline directory. checkRoot has
// accepted the same bytes, so an error here is not expected.
func (r Root) inline() ([]Entry, error) {
	return readEntries(r.Inline[:r.Size], int(r.Count), Whole())
}

// last is the last hash of r, which must be sound.
func (r Range) last() uint64 {
	return r.Start + 1<<r.Bits - 1
}

// lastCookie is the last cookie that an entry in r can have.
func (r Range) lastCookie() uint64 {
	return r.last()<<groupBits | (minCookie - 1)
}

// childFrom is the index of the first child whose range ends at or after hash, or
// len(children). The hash can be before that range: a gap between two children
// holds no names (ADR 0066 §3).
func childFrom(children []Child, hash uint64) int {
	return sort.Search(len(children), func(i int) bool { return children[i].Range.last() >= hash })
}

// judgeHashes is RuleHash for entries of the block ref, or of the root if ref is
// zero (ADR 0066 §9).
func (d *Dirs) judgeHashes(ref block.Ref, entries []Entry) error {
	for _, e := range entries {
		if d.hasher.DirHash(e.Name) != hashOf(e.Cookie) {
			return &MalformedError{Ref: ref, Rule: RuleHash}
		}
	}
	return nil
}

// Group returns the stored entries that have the hash of name, ascending. Name is
// there if one of them has it. It judges RuleHash for them and for the first and
// the last entry of the leaf, or for all entries of an inline directory (ADR 0066
// §9). Each name in the result is a copy of its own, so a result that is kept
// keeps neither a block nor the text of a leaf alive.
//
// It fetches at most 4 blocks. A block on the way to the hash that is damaged or
// missing, or of a version that this release does not know, is an error, and never
// an empty group.
func (d *Dirs) Group(ctx context.Context, r Root, name string) ([]Entry, error) {
	if err := checkRoot(r, d.limits); err != nil {
		return nil, err
	}
	hash := d.hasher.DirHash(name)
	if r.Name == (seal.Name{}) {
		entries, err := r.inline()
		if err != nil {
			return nil, err
		}
		if err := d.judgeHashes(block.Ref{}, entries); err != nil {
			return nil, err
		}
		return cloneEntries(withHash(entries, hash)), nil
	}

	// The level goes down by one at each step, whatever the bucket holds.
	at, want := r.top()
	for want.Level > 0 {
		children, err := d.fetchNode(ctx, at, want)
		if err != nil {
			return nil, err
		}
		i := childFrom(children, hash)
		if i == len(children) || hash < children[i].Range.Start {
			return nil, nil
		}
		at, want = children[i].Name, want.below(children[i])
	}
	entries, err := d.fetchLeaf(ctx, at, want)
	if err != nil {
		return nil, err
	}

	// A leaf has an entry, by RuleCount. The two at its ends show a wrong key at
	// the first look into any directory (ADR 0066 §9).
	group := withHash(entries, hash)
	for _, judged := range [][]Entry{group, entries[:1], entries[len(entries)-1:]} {
		if err := d.judgeHashes(leafRef(at), judged); err != nil {
			return nil, err
		}
	}
	return cloneEntries(group), nil
}

// withHash is the part of the entries whose cookies hold the hash.
func withHash(entries []Entry, hash uint64) []Entry {
	first := sort.Search(len(entries), func(i int) bool { return hashOf(entries[i].Cookie) >= hash })
	entries = entries[first:]
	after := sort.Search(len(entries), func(i int) bool { return hashOf(entries[i].Cookie) > hash })
	return entries[:after]
}

// cloneEntries copies the entries with their names. The names of a decoded leaf
// share one copy of its text, which one name would keep alive. It returns nil for
// no entries.
func cloneEntries(entries []Entry) []Entry {
	if len(entries) == 0 {
		return nil
	}
	own := make([]Entry, len(entries))
	for i, e := range entries {
		e.Name = strings.Clone(e.Name)
		own[i] = e
	}
	return own
}

// Place returns the cookie of a new name. group is every entry that has its hash
// now, in any order. It returns ErrFull for a group of GroupMax, and ErrInvalid if
// group has the name, another hash, or one cookie twice. A group with such a fault
// gives ErrInvalid also if it is full.
//
// The cookie has the lowest c that is free (ADR 0066 §1). Place does not judge the
// name by ADR 0066 §7: that is the caller's to do, and Splice refuses an entry
// with a name that no entry can have.
func (d *Dirs) Place(name string, group []Entry) (uint64, error) {
	hash := d.hasher.DirHash(name)
	var used [GroupMax]bool
	for _, e := range group {
		c := e.Cookie & (minCookie - 1)
		if e.Name == name || hashOf(e.Cookie) != hash || used[c] {
			return 0, ErrInvalid
		}
		used[c] = true
	}
	if len(group) >= d.limits.group {
		return 0, ErrFull
	}
	// The group has fewer entries than there are values of c, so one is free.
	c := uint64(0)
	for used[c] {
		c++
	}
	return hash<<groupBits | c, nil
}

// Page is the stored entries of a range of cookies: all those above the cookie
// that After was given, up to Through. Through is LastCookie if no leaf comes after
// the one of the page, if Entries is empty, and for an inline directory. Else it is
// the last cookie of that leaf's range.
//
// The names share one copy of the text of their leaf: one name that is kept keeps
// all of it.
type Page struct {
	Entries []Entry
	Through uint64
}

// After returns the first page above cookie. Its Entries are empty only if no
// stored entry is above cookie. Any cookie is valid. It judges RuleHash for the
// entries that it returns (ADR 0066 §9).
//
// It judges the root, and then fetches no block whose range ends at or before
// cookie: nothing in it can be above, so damage there is no error of this call. A
// cookie from LastCookie on costs no fetch, and any other at most 7. A block that
// it fetches and that is damaged or missing, or of a version that this release does
// not know, is an error, and never an empty page (ADR 0066 §9, §11).
func (d *Dirs) After(ctx context.Context, r Root, cookie uint64) (Page, error) {
	if err := checkRoot(r, d.limits); err != nil {
		return Page{}, err
	}
	nothing := Page{Through: LastCookie}
	// No entry has a cookie above LastCookie. So cookie+1 below cannot wrap, and
	// its hash is one of the 2^56.
	if cookie >= LastCookie {
		return nothing, nil
	}
	if r.Name == (seal.Name{}) {
		entries, err := r.inline()
		if err != nil {
			return Page{}, err
		}
		entries = above(entries, cookie)
		if err := d.judgeHashes(block.Ref{}, entries); err != nil {
			return Page{}, err
		}
		return Page{Entries: entries, Through: LastCookie}, nil
	}

	at, want := r.top()
	page, found, err := d.pageBelow(ctx, at, want, cookie, false)
	if err != nil {
		return Page{}, err
	}
	if !found {
		return nothing, nil
	}
	return page, nil
}

// pageBelow returns the page of the first leaf in the block at that has an entry
// above cookie, or false if there is none. more says that a leaf comes after the
// block.
//
// There is one call for each level, so the bucket cannot make the stack grow. Nor
// can it keep the loop going. Only the first child can hold the cookie and be
// without an entry above it. Every later one begins above it, and has an entry, by
// RuleSum and RuleChild. So at most two ways down are taken, which share the top:
// 4 blocks and 3 (ADR 0066 §9).
func (d *Dirs) pageBelow(ctx context.Context, at seal.Name, want Expect, cookie uint64, more bool) (Page, bool, error) {
	if want.Level == 0 {
		entries, err := d.fetchLeaf(ctx, at, want)
		if err != nil {
			return Page{}, false, err
		}
		entries = above(entries, cookie)
		if len(entries) == 0 {
			return Page{}, false, nil
		}
		if err := d.judgeHashes(leafRef(at), entries); err != nil {
			return Page{}, false, err
		}
		through := LastCookie
		if more {
			through = want.Range.lastCookie()
		}
		return Page{Entries: entries, Through: through}, true, nil
	}

	children, err := d.fetchNode(ctx, at, want)
	if err != nil {
		return Page{}, false, err
	}
	// The hash of cookie+1, and not of cookie: if cookie is the last one with its
	// hash, no entry of that hash is above it.
	for i := childFrom(children, hashOf(cookie+1)); i < len(children); i++ {
		c := children[i]
		page, found, err := d.pageBelow(ctx, c.Name, want.below(c), cookie, more || i < len(children)-1)
		if err != nil || found {
			return page, found, err
		}
	}
	return Page{}, false, nil
}

// above is the part of the entries with a cookie above the given one, and nil if
// there is none.
func above(entries []Entry, cookie uint64) []Entry {
	first := sort.Search(len(entries), func(i int) bool { return entries[i].Cookie > cookie })
	if first == len(entries) {
		return nil
	}
	return entries[first:]
}
