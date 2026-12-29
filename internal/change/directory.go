package change

// The names of directories: what a run of a step looks up and changes, and which old
// blocks and how much room that needs. dir.Missing judges the changes and their
// entries, so there is no rule for a name here.
//
// Spec: docs/adr/0066-a-directory-is-sorted-by-a-keyed-hash-and-cut-by-halving-so-equal-entries-give-an-equal-tree.md §1, §8;
// docs/adr/0068-a-call-that-must-be-durable-waits-for-a-consistency-point-that-it-shares.md §1, §3, §8, §13

import (
	"context"
	"maps"
	"math"
	"slices"
	"strings"

	"strata/internal/block"
	"strata/internal/dir"
	"strata/internal/inode"
	"strata/internal/seal"
	"strata/internal/vfs"
)

const (
	// dirHeader, dirChild and leastEntry are the lengths of the header of a leaf or a
	// node, of a child in a node, and of the shortest entry (ADR 0066 §2).
	dirHeader  = 16
	dirChild   = 52
	leastEntry = 19
)

// noNames stands for the names of a set that has none. Nobody changes it.
var noNames names

// namesOf returns the names that the two sets have of a directory, without what a
// later change hides. Neither result is nil.
func (s *Sets) namesOf(d inode.Number) (live, sealed *names) {
	live, sealed = &noNames, &noNames
	top, below := s.entriesOf(d)
	if top != nil {
		live = &top.names
	}
	if below != nil && (top == nil || !top.isNew && !top.isFree) {
		sealed = &below.names
	}
	return live, sealed
}

// setSums is what the changes of both sets add to a range of the stored directory.
func (o *stepObject) setSums(r dir.Range) dir.Sums {
	sums, more := o.sealedNames.sums(r), o.liveNames.sums(r)
	sums.Bytes += more.Bytes
	sums.Count += more.Count
	for level := range sums.Splits {
		sums.Splits[level] += more.Splits[level]
	}
	return sums
}

// directory returns the notes on a directory that is in use.
func (s *Step) directory(d inode.Number) (*stepObject, error) {
	o, err := s.used(d)
	if err != nil {
		return nil, err
	}
	if o.record.Type != vfs.TypeDir {
		return nil, ErrInvalid
	}
	return o, nil
}

// group returns the notes on a directory, and the newest entries that have the hash
// of name.
func (s *Step) group(d inode.Number, name string) (*stepObject, []dir.Entry, error) {
	o, err := s.directory(d)
	if err != nil {
		return nil, nil, err
	}
	r := s.run
	hash := r.sets.hasher.DirHash(name)
	if group, ok := o.groups[hash]; ok {
		return o, group, nil
	}
	group, err := r.dirs.Group(context.Background(), o.dir, name)
	if err == errLacked {
		return nil, nil, ErrAgain
	}
	if err != nil {
		return nil, nil, err
	}
	// No hash is 0, so there is a cookie before the first one.
	before := hash<<hashShift - 1
	for _, t := range []*names{o.sealedNames, o.liveNames} {
		for c := range t.ascend(before) {
			if c.Cookie>>hashShift != hash {
				break
			}
			group = withEntry(group, c.Cookie, c.New)
		}
	}
	if o.groups == nil {
		o.groups = make(map[uint64][]dir.Entry)
	}
	o.groups[hash] = group
	return o, group, nil
}

// withEntry puts e in the place of what the group has at cookie. The zero Entry is
// nothing. The group is not used again.
func withEntry(group []dir.Entry, cookie uint64, e dir.Entry) []dir.Entry {
	group = slices.DeleteFunc(group, func(have dir.Entry) bool { return have.Cookie == cookie })
	if e != (dir.Entry{}) {
		group = append(group, e)
	}
	return group
}

// indexOf is where the group has the name, or -1.
func indexOf(group []dir.Entry, name string) int {
	return slices.IndexFunc(group, func(e dir.Entry) bool { return e.Name == name })
}

// Lookup returns the entry of a name, and false if the directory does not have it. A d
// that is no directory in use gives ErrInvalid.
//
// If it gives an entry, and then Object says in the same run that the record of that is
// free, no creation gets the number until a restart, as after Avoid. That does not go
// for an object that the run itself freed.
func (s *Step) Lookup(d inode.Number, name string) (dir.Entry, bool, error) {
	_, group, err := s.group(d, name)
	if err != nil {
		return dir.Entry{}, false, err
	}
	i := indexOf(group, name)
	if i < 0 {
		return dir.Entry{}, false, nil
	}
	s.run.named[inode.Number(group[i].Number)] = struct{}{}
	return group[i], true, nil
}

// Link adds a name, or replaces what it names. It changes no record.
//
// It is always a change of the directory, also if the name has this entry already. An
// object that no entry can have gives ErrInvalid. A directory that has 128 other names
// with this hash gives dir.ErrFull. A name that no entry can have gives dir.ErrInvalid,
// but only Look and Apply say so.
func (s *Step) Link(d inode.Number, name string, to inode.Number, t vfs.FileType) error {
	if _, err := s.directory(d); err != nil {
		return err
	}
	isType := t == vfs.TypeReg || t == vfs.TypeDir || t == vfs.TypeLnk
	if to <= inode.Root || to > inode.MaxNumber || !isType {
		return ErrInvalid
	}
	o, group, err := s.group(d, name)
	if err != nil {
		return err
	}
	// The set keeps the name, and must not keep a longer text of the caller with it.
	e := dir.Entry{Number: uint64(to), Type: t, Name: strings.Clone(name)}
	if i := indexOf(group, name); i >= 0 {
		e.Cookie = group[i].Cookie
	} else if e.Cookie, err = s.run.dirs.Place(name, group); err != nil {
		return err
	}
	o.setEntry(e.Cookie, e)
	return nil
}

// Unlink removes a name, which must be there. It changes no record.
//
// It is always a change of the directory, also for a name that the step itself linked.
func (s *Step) Unlink(d inode.Number, name string) error {
	o, group, err := s.group(d, name)
	if err != nil {
		return err
	}
	i := indexOf(group, name)
	if i < 0 {
		return ErrInvalid
	}
	o.setEntry(group[i].Cookie, dir.Entry{})
	return nil
}

// setEntry notes what a cookie has from now on. The run has the group of its hash.
func (o *stepObject) setEntry(cookie uint64, e dir.Entry) {
	hash := cookie >> hashShift
	var before dir.Entry
	for _, have := range o.groups[hash] {
		if have.Cookie == cookie {
			before = have
		}
	}
	c := o.names[cookie]
	if c == nil {
		if o.names == nil {
			o.names = make(map[uint64]*dir.Change)
		}
		c = &dir.Change{Cookie: cookie, Old: before}
		o.names[cookie] = c
	}
	c.New = e
	o.groups[hash] = withEntry(o.groups[hash], cookie, e)
	o.bytes += int64(e.Size() - before.Size())
	if before != (dir.Entry{}) {
		o.count--
	}
	if e != (dir.Entry{}) {
		o.count++
	}
	o.isChanged = true
}

// newestSums is the bytes and the number of the entries now. A changed bucket can have
// a root with false sums, so they can come out below 0.
func (o *stepObject) newestSums() (size uint64, count uint32) {
	return uint64(max(o.bytes, 0)), uint32(min(max(o.count, 0), math.MaxUint32))
}

// planNames works out which old blocks the changed names of a directory need (§3).
func (r *run) planNames(o *stepObject) error {
	if !o.isThere || len(o.names) == 0 {
		return nil
	}
	for _, cookie := range slices.Sorted(maps.Keys(o.names)) {
		// One with equal entries is only a place, which Missing allows.
		o.changes = append(o.changes, *o.names[cookie])
	}
	var asked []block.Ref
	refs, splits, err := r.sets.dirs.Missing(o.dir, o.setSums, o.changes, func(ref block.Ref) ([]byte, bool) {
		asked = append(asked, ref)
		r.dirBlocks[ref] = true
		plaintext, _ := r.held(ref)
		_, isJudged := r.need.judged[ref]
		return plaintext, isJudged || r.sets.isJudged(ref)
	})
	if err != nil {
		return err
	}
	for _, ref := range refs {
		r.lack(ref)
	}
	if len(refs) > 0 {
		return nil
	}
	o.splits = splits
	for _, ref := range asked {
		r.need.judged[ref] = struct{}{}
	}
	return nil
}

// namesCharge is what the changed names add to the charge of the live set, without the
// blocks (§8). Each thing counts with what it adds, and never less than 0.
func (o *stepObject) namesCharge() int64 {
	var sum int64
	left := o.liveNames.len()
	for _, c := range o.changes {
		before := int64(0)
		if have := o.liveNames.find(c.Cookie); have != nil {
			c.Old, before = have.Old, nameCharge(have)
			left--
		}
		if c.Old != c.New {
			sum += max(nameCharge(&c)-before, 0)
			left++
		}
	}
	if o.liveNames.len() == 0 && left > 0 {
		sum += kib
	}

	var splits, more int64
	for _, net := range o.liveNames.sums(dir.Whole()).Splits {
		splits += net
	}
	for i := range o.splits {
		for level := range dir.MaxDepth {
			more += netOf(&o.splits[i], level, math.MaxUint64)
		}
	}
	return sum + splitCharge*max(max(splits+more, 0)-max(splits, 0), 0)
}

// fetchName is fetch for a look-up in a directory.
func (r *run) fetchName(ref block.Ref) ([]byte, error) {
	if _, ok := r.dirBlocks[ref]; !ok {
		r.dirBlocks[ref] = false
	}
	return r.fetch(ref)
}

// measureNames is measure for the tree of one directory.
func (r *run) measureNames(root dir.Root) {
	if root.Name == (seal.Name{}) {
		return
	}
	c := claim{length: maxBlock}
	if root.Depth == 0 {
		c = claim{length: dirHeader + int64(root.Size), count: int64(root.Count)}
	}
	r.measureName(root.Name, dir.Expect{
		Level: int(root.Depth),
		Range: dir.Whole(),
		Top:   true,
		Sum:   dir.Sum{Bytes: root.Size, Count: root.Count},
	}, c)
}

// measureName notes what is claimed of a block of a directory if it is lacked, and else
// goes on below it.
func (r *run) measureName(name seal.Name, want dir.Expect, c claim) {
	ref := block.Ref{Kind: seal.KindIndirect, Name: name}
	if want.Level == 0 {
		ref.Kind = seal.KindDirent
	}
	if _, ok := r.asked[ref]; !ok {
		return
	}
	plaintext := r.peek(ref)
	if plaintext == nil {
		r.claimed[ref] = r.claimed[ref].larger(c)
		return
	}
	if want.Level == 0 {
		return
	}
	children, err := dir.DecodeNode(plaintext, want)
	if err != nil {
		return // the step has this error already
	}
	for _, kid := range children {
		c := claim{length: dirHeader + dirChild*int64(kid.Sum.Nodes)}
		if want.Level == 1 {
			c = claim{length: dirHeader + int64(kid.Sum.Bytes), count: int64(kid.Sum.Count)}
		}
		r.measureName(kid.Name, dir.Expect{Level: want.Level - 1, Range: kid.Range, Sum: kid.Sum}, c)
	}
}

// firstAfter returns the change of the lowest cookie above after, or false.
func firstAfter(t *names, after uint64) (dir.Change, bool) {
	for c := range t.ascend(after) {
		return c, true
	}
	return dir.Change{}, false
}

// DirView is the changed names after one cookie.
type DirView struct {
	ObjectView
	Changes []dir.Change // ascending
	More    bool         // there are changes after the last one
}

// ViewDir is ViewObject with at most so many changed names whose cookies are above
// after. Old of each is what Root has, and New is the newest. A name that is again as in
// Root is left out.
//
// most bounds the names that it returns, and not those that it looks at. So the hold of
// the gate grows with the changed names of the directory that cancel out between the
// two sets.
func (s *Sets) ViewDir(d inode.Number, after uint64, most int) DirView {
	s.gate.RLock()
	defer s.gate.RUnlock()
	return s.viewDir(d, after, math.MaxUint64, most)
}

// ViewNames is ViewDir of d, and ViewObject of each of numbers in their order, in one shared hold of the gate.
// If d is gone, the objects are there all the same.
func (s *Sets) ViewNames(d inode.Number, after uint64, most int, numbers []inode.Number) (DirView, []ObjectView) {
	s.gate.RLock()
	defer s.gate.RUnlock()
	return s.viewDir(d, after, math.MaxUint64, most), s.viewObjects(numbers)
}

// ViewName is ViewNames with the changed names that have the hash of name, and no others. More is false.
func (s *Sets) ViewName(d inode.Number, name string, numbers []inode.Number) (DirView, []ObjectView) {
	hash := s.hasher.DirHash(name)
	// No hash is 0, so there is a cookie before the first one.
	after := hash<<hashShift - 1
	last := after + 1<<hashShift
	s.gate.RLock()
	defer s.gate.RUnlock()
	return s.viewDir(d, after, last, math.MaxInt), s.viewObjects(numbers)
}

// viewDir is ViewDir for a holder of the gate, with no name whose cookie is above last.
// In each set it looks at one such name at most.
func (s *Sets) viewDir(d inode.Number, after, last uint64, most int) DirView {
	v := DirView{ObjectView: s.viewObject(d)}
	if v.IsGone {
		return v
	}
	next := func(t *names, after uint64) (dir.Change, bool) {
		c, ok := firstAfter(t, after)
		return c, ok && c.Cookie <= last
	}
	live, sealed := s.namesOf(d)
	top, isTop := next(live, after)
	below, isBelow := next(sealed, after)
	for isTop || isBelow {
		c := top
		hasBoth := isTop && isBelow && top.Cookie == below.Cookie
		switch {
		case hasBoth:
			c.Old = below.Old
		case !isTop || isBelow && below.Cookie < top.Cookie:
			c = below
		}
		if c.Old != c.New {
			if len(v.Changes) >= most {
				v.More = true
				return v
			}
			v.Changes = append(v.Changes, c)
		}
		if isTop && top.Cookie == c.Cookie {
			top, isTop = next(live, c.Cookie)
		}
		if isBelow && below.Cookie == c.Cookie {
			below, isBelow = next(sealed, c.Cookie)
		}
	}
	return v
}

// SealedDir is the changed names of a directory.
type SealedDir struct {
	Number  inode.Number
	IsNew   bool         // it begins as an empty directory
	Changes []dir.Change // at least one
}

// Dirs is each directory that keeps a changed name. It is made anew at each call.
func (z *Sealed) Dirs() []SealedDir {
	var dirs []SealedDir
	for _, d := range slices.Sorted(maps.Keys(z.set.objects)) {
		o := z.set.objects[d]
		if o.names.len() == 0 {
			continue
		}
		changes := make([]dir.Change, 0, o.names.len())
		for c := range o.names.ascend(0) {
			changes = append(changes, c)
		}
		dirs = append(dirs, SealedDir{Number: d, IsNew: o.isNew, Changes: changes})
	}
	return dirs
}
