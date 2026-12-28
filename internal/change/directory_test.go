package change_test

// Tests of directories, part P5b of ADR 0068, stage 3: Lookup, Link, Unlink, ViewDir and Dirs, the
// blocks of directories that a step needs and that LetGo judges, and their charge. §8 and §13 there
// have the contract, §14 the tests, and ADR 0066 the tree of a directory.

import (
	"context"
	"errors"
	"fmt"
	"math"
	"math/rand/v2"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"strata/internal/block"
	"strata/internal/change"
	"strata/internal/dir"
	"strata/internal/inode"
	"strata/internal/seal"
	"strata/internal/tree"
	"strata/internal/vfs"
)

const (
	// Two directories of most tests. Their records are in block 0 of the inode file, as is that of
	// fileB.
	dirA inode.Number = 10
	dirB inode.Number = 11

	// dirCharge is that of a directory with a changed name: the object, and its names.
	dirCharge = objectCharge + kib

	// The charges of a name of 255 bytes: a new one, one that gets another number, and one that goes.
	// The entry has 273 bytes.
	longLinked   = kib + 255 + 273
	longReplaced = kib + 2*255 + 273
	longGone     = kib + 255

	// splitCharge is that of a split.
	splitCharge = 3 * kib
)

// The halves of all hashes.
var (
	lowerHalf = dir.Range{Start: 0, Bits: 55}
	upperHalf = dir.Range{Start: 1 << 55, Bits: 55}
)

// leafLength is the length of a leaf of entries with names of 255 bytes. 240 of them fill it.
func leafLength(entries int64) int64 {
	return 16 + 273*entries
}

// leafCharge is that of an old leaf with such entries that one set needs, and of what replaces it.
func leafCharge(entries int64) int64 {
	return 3*leafLength(entries) + 48*entries + 2*kib
}

// longName is a name of 255 bytes with this hash. Another i gives another name.
func longName(hash uint64, i int) string {
	s := fmt.Sprintf("#%014x-%d-", hash, i)
	return s + strings.Repeat("n", 255-len(s))
}

// longNames are n names of 255 bytes with hashes at equal distances in r.
func longNames(r dir.Range, n int) []string {
	var names []string
	step := uint64(1) << r.Bits / uint64(n+1)
	for i := range n {
		names = append(names, longName(r.Start+uint64(i+1)*step, 0))
	}
	return names
}

// halvesOf are names of 255 bytes, so many in the lower half of all hashes, and in the upper one.
func halvesOf(low, high int) []string {
	return append(longNames(lowerHalf, low), longNames(upperHalf, high)...)
}

// enter puts a file into a listing.
func enter(l *listing, name string, n inode.Number) {
	v := newOverlay(l)
	v.link(name, n, vfs.TypeReg)
	v.commit()
}

// withDirs is a filesystem with fileB and with these stored directories. Each name has a number that
// no other has. But if file is not empty, that is one more name in dirA, for fileB.
func withDirs(t testing.TB, file string, names map[inode.Number][]string) *filesystem {
	t.Helper()
	f := newFilesystem(t, slot, map[inode.Number]*builtFile{fileB: build(t, fullModel(slot, 200))})
	f.letsGoFirst = true
	f.stockDirs(file, names)
	return f
}

// stockDirs puts directories into the stored root, as withDirs says, and makes new Sets.
func (f *filesystem) stockDirs(file string, names map[inode.Number][]string) {
	f.t.Helper()
	records := make(map[inode.Number]inode.Record)
	var blocks []tree.Block
	for d, some := range names {
		l := newListing()
		for _, name := range some {
			enter(l, name, f.newNumber())
		}
		if d == dirA && file != "" {
			enter(l, file, fileB)
		}
		r := newDir(inode.Root)
		if len(l.entries) > 0 {
			root, made, err := f.dirs.Splice(context.Background(), dir.Root{}, differences(nil, l))
			f.must(err)
			r.Dir = root
			blocks = append(blocks, made...)
		}
		records[d] = r
		f.names[d], f.below[d] = l, l.clone()
	}
	f.stock(records, blocks...)
}

// dirRoot is what the stored root has for a directory.
func (f *filesystem) dirRoot(d inode.Number) dir.Root {
	f.t.Helper()
	raw, err := f.file.Read(context.Background(), f.root, d)
	f.must(err)
	_, r, err := f.codec.Judge(d, &raw)
	f.must(err)
	return r.Dir
}

// leavesIn are the leaves of a directory, ascending, without their entries. A directory in its
// record has none.
func leavesIn(t testing.TB, dirs *dir.Dirs, r dir.Root) []dir.Item {
	t.Helper()
	var all []dir.Item
	err := dirs.Walk(context.Background(), r, func(i dir.Item) (bool, error) {
		if i.Level == 0 && i.Ref != (block.Ref{}) {
			all = append(all, i)
		}
		return i.Level > 0, i.Err
	})
	if err != nil {
		t.Fatalf("Walk = %v, want nil (ADR 0066 §11)", err)
	}
	return all
}

// leavesOf are the leaves of a stored directory.
func (f *filesystem) leavesOf(d inode.Number) []dir.Item {
	f.t.Helper()
	return leavesIn(f.t, f.dirs, f.dirRoot(d))
}

// newLeaves are the leaves that a directory has when all its changes are stored. A splice of the
// test makes them, in a store of its own.
func (f *filesystem) newLeaves(d inode.Number) []dir.Item {
	f.t.Helper()
	s := newStore()
	dirs, err := dir.New(s, hasher{})
	f.must(err)
	root, blocks, err := dirs.Splice(context.Background(), dir.Root{}, differences(nil, f.names[d]))
	f.must(err)
	for _, b := range blocks {
		s.put(b.Ref, b.Plaintext)
	}
	return leavesIn(f.t, dirs, root)
}

// intoEach links one more name of 255 bytes into the range of each of these leaves.
func (f *filesystem) intoEach(d inode.Number, leaves []dir.Item) []op {
	var ops []op
	for _, i := range leaves {
		ops = append(ops, link(d, longName(i.Range.Start+1, 1), f.newNumber()))
	}
	return ops
}

// linkAll links new names in a directory.
func (f *filesystem) linkAll(d inode.Number, names []string) []op {
	var ops []op
	for _, name := range names {
		ops = append(ops, link(d, name, f.newNumber()))
	}
	return ops
}

// wantBadNames checks that err is a *dir.MalformedError that blames this block. A rule of 0 is any.
func (f *filesystem) wantBadNames(what string, err error, r block.Ref, rule dir.Rule) {
	f.t.Helper()
	var bad *dir.MalformedError
	if !errors.As(err, &bad) || bad.Ref != r || rule != 0 && bad.Rule != rule {
		f.fatal("%s: the call ends with %v, want a *dir.MalformedError for %v, with the rule %v if that is not 0 (ADR 0068 §3, §13)", what, err, r,
			rule)
	}
}

// touchFile is a change of fileB that is no change of a directory.
func (f *filesystem) touchFile() op {
	f.t.Helper()
	return setRecord(fileB, withMode(f.record(fileB), 0o600+uint32(f.counter%8)))
}

// endLow ends a point, and lets go to the end. The live set is then charged at most what both sets
// were (ADR 0068 §13). LetGo must have given false before the first Splice.
func (f *filesystem) endLow(p *point) {
	f.t.Helper()
	if !p.built {
		p.make()
	}
	live, sealed := f.charge()
	p.end()
	f.letGoAll()
	if now, _ := f.charge(); now > live+sealed {
		f.fatal("the sets were charged %d and %d before End, and the live one is charged %d after LetGo gave false, want at most %d (ADR 0068 §13)",
			live, sealed, now, live+sealed)
	}
}

// giveBackLow is endLow for a point that fails. One node of the inode file can come on top.
func (f *filesystem) giveBackLow(p *point) {
	f.t.Helper()
	live, sealed := f.charge()
	p.giveBack()
	f.letGoAll()
	if now, _ := f.charge(); now > live+sealed+inodeCharge {
		f.fatal("the sets were charged %d and %d before GiveBack, and the live one is charged %d after LetGo gave false, want at most %d "+
			"(ADR 0068 §13)", live, sealed, now, live+sealed+inodeCharge)
	}
}

// TestChargeOfNames covers ADR 0068 §8 and §13 by hand: the sum of each row is in the contract. All
// records are in one block of the inode file, nothing is held, and both sets are empty.
func TestChargeOfNames(t *testing.T) {
	ten := longNames(dir.Whole(), 10)
	t.Run("a Create and its Link, two times", func(t *testing.T) {
		f := withDirs(t, "", map[inode.Number][]string{dirA: nil})
		f.costs(138_268, create(dirA, newFile()), link(dirA, "alpha", created))
		f.costs(2_588, create(dirA, newFile()), link(dirA, "bravo", created))
		f.settle()
	})
	t.Run("Unlink and Free", func(t *testing.T) {
		f := withDirs(t, "alpha", map[inode.Number][]string{dirA: nil})
		f.costs(138_245, unlink(dirA, "alpha"), free(fileB, dirA))
		f.settle()
	})
	t.Run("a rename in one directory", func(t *testing.T) {
		f := withDirs(t, "alpha", map[inode.Number][]string{dirA: nil})
		f.costs(139_297, unlink(dirA, "alpha"), link(dirA, "bravo", fileB), f.touchFile())
		f.settle()
	})
	t.Run("Link and Unlink in one step", func(t *testing.T) {
		f := withDirs(t, "", map[inode.Number][]string{dirA: nil})
		f.costs(134_656, link(dirA, "alpha", f.newNumber()), unlink(dirA, "alpha"))
		f.settle()
	})
	t.Run("a Create and its Link beside a leaf", func(t *testing.T) {
		f := withDirs(t, "", map[inode.Number][]string{dirA: ten})
		c := f.call(create(dirA, newFile()), link(dirA, "alpha", created))
		last := int64(0)
		f.eachLook(c, func() { last = c.need.Charge() })
		if last != 73_556 {
			f.fatal("Charge = %d at the look that lacks the leaf, want 73,556 (ADR 0068 §13)", last)
		}
		f.finish(c)
		if got := c.need.Charge(); got != 149_034 || c.after-c.before != got {
			f.fatal("Charge = %d, and the live charge rises by %d, want 149,034 for both (ADR 0068 §13)", got, c.after-c.before)
		}
		f.settle()
	})
	t.Run("a Lookup, and a SetRecord of a file", func(t *testing.T) {
		f := withDirs(t, "", map[inode.Number][]string{dirA: ten})
		f.costs(141_652, lookup(dirA, ten[4]), f.touchFile())
		f.settle()
	})
	t.Run("a Lookup of a name that is not there", func(t *testing.T) {
		f := withDirs(t, "", map[inode.Number][]string{dirA: ten})
		f.costs(141_652, lookup(dirA, "alpha"), f.touchFile())
		f.settle()
	})
	t.Run("Unlink and Free, so that two leaves join", func(t *testing.T) {
		name := longName(5, 0)
		f := withDirs(t, name, map[inode.Number][]string{dirA: halvesOf(1, 239)})
		if n := len(f.leavesOf(dirA)); n != 2 {
			f.fatal("the directory has %d leaves, and the case needs 2 (ADR 0066 §3)", n)
		}
		f.costs(354_762, unlink(dirA, name), free(fileB, dirA))
		f.point()
		if n := len(f.leavesOf(dirA)); n != 1 {
			f.fatal("the directory has %d leaves after the point, want 1 (ADR 0066 §3)", n)
		}
		f.settle()
	})
}

// TestChargeOfASplit covers ADR 0068 §8: a split has 3 KiB, and a join in the same set takes that out.
func TestChargeOfASplit(t *testing.T) {
	names := longNames(dir.Whole(), 240)
	f := withDirs(t, "", map[inode.Number][]string{dirA: names})
	if n := len(f.leavesOf(dirA)); n != 1 {
		f.fatal("the directory has %d leaves, and the case needs a full one (ADR 0066 §3)", n)
	}
	const own = dirCharge + longLinked + 2*inodeCharge
	f.costs(own+leafCharge(240)+splitCharge, link(dirA, longName(7, 0), f.newNumber()))
	f.do(unlink(dirA, names[200]))
	f.wantCharges("after the Unlink that lets the leaves join again", own+longGone+leafCharge(240), 0)
	f.settle()
}

// TestNamesInCounts covers ADR 0068 §13: each Link and Unlink is a change, a Lookup is none, and a
// set keeps the net of its names. The harness checks Spend, the number of the set, and Dirs.
func TestNamesInCounts(t *testing.T) {
	setup := func(t *testing.T) (*filesystem, inode.Number) {
		f := withDirs(t, "", map[inode.Number][]string{dirA: {"alpha", "bravo"}, dirB: nil})
		e, _ := newOverlay(f.names[dirA]).find("alpha")
		return f, inode.Number(e.Number)
	}
	t.Run("the entry that is there", func(t *testing.T) {
		f, n := setup(t)
		f.do(link(dirA, "alpha", n))
		f.wantCounts("after a Link with the entry that is there", 1, 0)
		f.settle()
	})
	t.Run("a new name, and back", func(t *testing.T) {
		f, _ := setup(t)
		f.do(link(dirA, "charlie", f.newNumber()))
		f.wantCounts("after a Link", 2, 0)
		f.do(unlink(dirA, "charlie"))
		f.wantCounts("after the Unlink of that name", 1, 0)
		f.do(link(dirB, "charlie", f.newNumber()), unlink(dirB, "charlie"))
		f.wantCounts("after both in one step in another directory", 2, 0)
		f.seal().end()
		f.settle()
	})
	t.Run("a stored name, and back", func(t *testing.T) {
		f, n := setup(t)
		f.do(unlink(dirA, "alpha"))
		f.wantCounts("after an Unlink", 2, 0)
		f.do(link(dirA, "alpha", n))
		f.wantCounts("after a Link with the stored entry", 1, 0)
		f.do(link(dirA, "alpha", f.newNumber()))
		f.wantCounts("after a Link with another number", 2, 0)
		f.settle()
	})
	t.Run("a rename to another directory", func(t *testing.T) {
		f, n := setup(t)
		f.do(unlink(dirA, "alpha"), link(dirB, "delta", n))
		f.wantCounts("after a rename", 4, 0)
		f.seal()
		f.wantCounts("after the seal", 0, 4)
		f.settle()
	})
	t.Run("a Lookup", func(t *testing.T) {
		f, _ := setup(t)
		f.still("a Lookup", func() {
			f.do(lookup(dirA, "alpha"), lookup(dirA, "nobody"), lookup(dirB, "alpha"))
		})
		f.settle()
	})
}

// TestErrorsOfNames covers the errors of Lookup, Link and Unlink, and those of Free (ADR 0068 §13).
func TestErrorsOfNames(t *testing.T) {
	const full, free50 inode.Number = 12, 50
	var group []string
	for i := range 128 {
		group = append(group, fmt.Sprintf("%s-%d", longName(77, 0)[:15], i))
	}
	f := withDirs(t, "", map[inode.Number][]string{dirA: {"alpha", "bravo"}, dirB: nil, full: group})
	n := f.newNumber()
	for _, d := range []inode.Number{0, free50, fileB, inode.MaxNumber, inode.MaxNumber + 1, math.MaxUint64} {
		for _, o := range []op{lookup(d, "alpha"), link(d, "alpha", n), unlink(d, "alpha")} {
			f.refused(o.String(), stepOf(o), change.ErrInvalid)
		}
	}
	for _, to := range []inode.Number{0, inode.Root, inode.MaxNumber + 1, math.MaxUint64} {
		o := link(dirA, "charlie", to)
		f.refused(o.String(), stepOf(o), change.ErrInvalid)
	}
	for _, kind := range []vfs.FileType{0, 3, 4, 6, 7, 255} {
		o := linkAs(dirA, "charlie", n, kind)
		f.refused(o.String(), stepOf(o), change.ErrInvalid)
	}
	for _, name := range []string{"", ".", "..", "a/b", "a\x00", strings.Repeat("n", 256)} {
		o := link(dirA, name, n)
		f.refused(o.String(), stepOf(o), dir.ErrInvalid)

		// The name is not there, and no entry can have it. The contract does not say which of the two
		// errors an Unlink gets, nor whether a Lookup only finds nothing.
		o = unlink(dirA, name)
		f.still(o.String(), func() {
			_, err := f.newCall(stepOf(o)).run()
			if !errors.Is(err, change.ErrInvalid) && !errors.Is(err, dir.ErrInvalid) {
				f.fatal("%v = %v, want ErrInvalid of change or of dir (ADR 0068 §13)", o, err)
			}
		})
		f.still("Lookup of "+short(name), func() {
			isThere := false
			_, err := f.newCall(func(s *change.Step) (err error) {
				_, isThere, err = s.Lookup(dirA, name)
				return err
			}).run()
			if isThere || err != nil && !errors.Is(err, dir.ErrInvalid) {
				f.fatal("Lookup of %s gives an entry: %v, and the error %v, want none, and nil or dir.ErrInvalid (ADR 0068 §13)", short(name), isThere,
					err)
			}
		})
	}
	f.refused("Unlink of a name that is not there", stepOf(unlink(dirA, "charlie")), change.ErrInvalid)
	f.refused("two times Unlink", stepOf(unlink(dirA, "alpha"), unlink(dirA, "alpha")), change.ErrInvalid)
	f.refused("Unlink of a name of another directory", stepOf(unlink(dirB, "alpha")), change.ErrInvalid)

	// 129 names of one hash, in the stored directory, and over both sets and the step.
	more := longName(77, 1)
	f.refused("a Link beside 128 names of that hash", stepOf(link(full, more, n)), dir.ErrFull)
	f.do(unlink(full, group[60]))
	f.refused("a Link of two names beside 127", stepOf(link(full, more, n), link(full, group[60], n)), dir.ErrFull)
	f.do(link(full, more, f.newNumber()))
	p := f.seal()
	f.refused("a Link beside 128 names of which the sealed set has one", stepOf(link(full, group[60], n)), dir.ErrFull)
	f.do(unlink(full, group[3]), link(full, group[60], n))
	p.end()

	f.refused("Free of a directory with stored names", stepOf(free(dirA, inode.Root)), change.ErrInvalid)
	f.refused("Free after one Unlink of two", stepOf(unlink(dirA, "alpha"), free(dirA, inode.Root)), change.ErrInvalid)
	f.refused("Link and Free of an empty directory", stepOf(link(dirB, "alpha", n), free(dirB, inode.Root)), change.ErrInvalid)
	f.do(link(dirB, "alpha", f.newNumber()))
	f.refused("Free of a directory with a name of the live set", stepOf(free(dirB, inode.Root)), change.ErrInvalid)
	p = f.seal()
	f.refused("Free of a directory with a name of the sealed set", stepOf(free(dirB, inode.Root)), change.ErrInvalid)
	f.do(unlink(dirB, "alpha"), free(dirB, inode.Root))
	f.do(unlink(dirA, "alpha"), unlink(dirA, "bravo"), free(dirA, inode.Root))
	p.end()
	f.settle()
}

// TestNameOfASymlink covers ADR 0068 §13: an entry has the type that Link gave, and a Link that changes
// the type alone is a change. The harness compares the entries with Lookup, the views and the store.
func TestNameOfASymlink(t *testing.T) {
	f := withDirs(t, "", map[inode.Number][]string{dirA: nil})
	n := f.newNumber()
	f.do(linkAs(dirA, "l", n, vfs.TypeLnk))
	f.point()
	f.do(link(dirA, "l", n))
	f.wantCounts("after a Link that changes the type alone", 2, 0)
	f.settle()
}

// TestNamesOfANewDirectory covers ADR 0068 §13: a new directory begins without names, also with a
// number that a directory with names had.
func TestNamesOfANewDirectory(t *testing.T) {
	for _, b := range []boundary{nothing, sealOnly, storedPoint, failedPoint} {
		t.Run(b.String(), func(t *testing.T) {
			f := withDirs(t, "", map[inode.Number][]string{dirA: {"alpha"}})
			c := f.call(create(dirA, newDir(dirA)), linkAs(dirA, "sub", created, vfs.TypeDir), link(created, "one", f.newNumber()))
			f.finish(c)
			d := c.made
			f.cross(b)
			f.do(append(f.linkAll(d, longNames(dir.Whole(), 20)), unlink(d, "one"))...)
			f.settle()

			var ops []op
			for _, e := range f.names[d].sorted() {
				ops = append(ops, unlink(d, e.Name))
			}
			f.do(append(ops, unlink(dirA, "sub"), free(d, dirA))...)
			f.settle()
			c = f.call(create(dirA, newDir(dirA)), linkAs(dirA, "sub", created, vfs.TypeDir))
			f.finish(c)
			if c.made != d {
				f.fatal("the new directory gets %d, and the case needs the number %d again (ADR 0065 §7)", c.made, d)
			}
			f.cross(b)
			f.do(link(d, "two", f.newNumber()))
			f.settle()
		})
	}
}

const (
	// namesSeed is the seed of the random histories of names.
	namesSeed = 68_053

	// nameHistories and nameGroups are their number, and how many run at the same time.
	nameHistories = 6
	nameGroups    = 3

	// smallDir is one more directory of each history. It goes to and fro between its record and one
	// leaf.
	smallDir inode.Number = 12

	// fewNames is the largest target for which a directory gets short names. So many of them always
	// fit in the record.
	fewNames = 2

	// shortest and longest are the lengths of a short name. Two entries of the longest have 96 bytes.
	shortest, longest = 22, 30

	// nameLooks is the limit of looks of a step of a history, which can have some 150 names.
	nameLooks = 2000
)

// nameHistory is one random history over directories, with records and data beside them.
type nameHistory struct {
	f      *filesystem
	rng    *rand.Rand
	dirs   []inode.Number
	target map[inode.Number]int // the number of names that a directory goes to
	next   int
	seen   *nameSeen
}

// nameSeen counts what the histories had.
type nameSeen struct {
	points, back, inline, leaf, node, splits, joins atomic.Int64

	// out counts the directories that went from the record to one leaf, and in those that went back.
	out, in atomic.Int64
}

// name is a new name for a directory. Its hash is often low, so that some ranges are cut many times.
// The name is short if the directory is to have few of them.
func (h *nameHistory) name(d inode.Number) string {
	h.next++
	hash := max(1, h.rng.Uint64()>>(8+h.rng.IntN(40)))
	name := longName(hash, h.next)
	if h.target[d] <= fewNames {
		// The first 22 bytes have the hash and the number of the name.
		return name[:shortest+h.rng.IntN(longest-shortest+1)]
	}
	if h.rng.IntN(4) == 0 {
		return name[:40+h.rng.IntN(200)]
	}
	return name
}

// remove takes an entry out, and frees its object if a step of the history made that.
func (h *nameHistory) remove(d inode.Number, e dir.Entry) []op {
	ops := []op{unlink(d, e.Name)}
	if n := inode.Number(e.Number); n < firstLinked {
		ops = append(ops, free(n, d))
	}
	return ops
}

// small changes smallDir. With more names than the record can hold, it keeps at most 2 of them. Else it
// gets 1 to 4 more.
func (h *nameHistory) small() []op {
	var ops []op
	entries := h.f.names[smallDir].sorted()
	if len(entries) > fewNames {
		for _, e := range entries[h.rng.IntN(fewNames+1):] {
			ops = append(ops, h.remove(smallDir, e)...)
		}
		return ops
	}
	for range 1 + h.rng.IntN(4) {
		ops = append(ops, link(smallDir, h.name(smallDir), h.f.newNumber()))
	}
	return ops
}

// ops is a random step. Most take one directory nearer to its target.
func (h *nameHistory) ops() []op {
	f, rng := h.f, h.rng
	d := h.dirs[rng.IntN(len(h.dirs))]
	if rng.IntN(6) == 0 {
		h.target[d] = []int{0, 2, 8, 120, 500, 1500}[rng.IntN(6)]
	}
	entries := f.names[d].sorted()
	isLong := func(e dir.Entry) bool { return len(e.Name) > longest }
	var ops []op
	switch away := h.target[d] - len(entries); {
	case away > 0:
		for range 1 + rng.IntN(min(away, 150)) {
			ops = append(ops, link(d, h.name(d), f.newNumber()))
		}
		if rng.IntN(3) == 0 {
			ops = append(ops, create(d, newFile()), link(d, h.name(d), created), write(created, 0, someBytes(rng.Uint64(), 100)))
		}
	case away < 0:
		n := 1 + rng.IntN(min(-away, 150))
		first := rng.IntN(len(entries) - n + 1)
		for _, e := range entries[first : first+n] {
			ops = append(ops, h.remove(d, e)...)
		}
	case len(entries) <= fewNames && slices.ContainsFunc(entries, isLong):
		// The few names that are left of many get short ones, so that they fit in the record.
		for _, e := range entries {
			if isLong(e) {
				ops = append(ops, unlink(d, e.Name), link(d, h.name(d), inode.Number(e.Number)))
			}
		}
	case len(entries) > 0:
		e := entries[rng.IntN(len(entries))]
		n := inode.Number(e.Number)
		switch k := rng.IntN(3); {
		case k == 0:
			to := h.dirs[rng.IntN(len(h.dirs))]
			ops = append(ops, unlink(d, e.Name), link(to, h.name(to), n))
		case k == 1 && n >= firstLinked:
			ops = append(ops, link(d, e.Name, f.newNumber()))
		default:
			ops = append(ops, unlink(d, e.Name), link(d, e.Name, n))
		}
	}
	if rng.IntN(4) == 0 {
		ops = append(ops, setRecord(d, withMode(f.record(d), rng.Uint32N(0o10000))))
	}
	if rng.IntN(2) == 0 {
		ops = append(ops, h.small()...)
	}
	if len(ops) == 0 || rng.IntN(4) == 0 {
		ops = append(ops, write(fileA, rng.Uint64N(20*slot), someBytes(rng.Uint64(), 1+rng.Uint64N(6000))))
	}
	return ops
}

// do is one whole random step.
func (h *nameHistory) do() {
	h.f.t.Helper()
	c := h.f.call(h.ops()...)
	c.limit = nameLooks
	h.f.note("a step: %v", c.ops)
	h.f.finish(c)
}

// under is the number of leaves of wide whose range has two or more leaves of narrow.
func under(narrow, wide []dir.Item) int64 {
	count := int64(0)
	for _, w := range wide {
		inside := 0
		for _, i := range narrow {
			if i.Range.Start >= w.Range.Start && i.Range.Start-w.Range.Start < 1<<w.Range.Bits {
				inside++
			}
		}
		if inside > 1 {
			count++
		}
	}
	return count
}

// count notes what a stored point did.
func (h *nameHistory) count(p *point) {
	h.f.t.Helper()
	h.seen.points.Add(1)
	isInline := func(r dir.Root) bool { return r.Size > 0 && r.Size <= dir.InlineSize }
	isLeaf := func(r dir.Root) bool { return r.Size > dir.InlineSize && r.Depth == 0 }
	for _, s := range p.dirs {
		if isInline(s.old) && isLeaf(s.next) {
			h.seen.out.Add(1)
		}
		if isLeaf(s.old) && isInline(s.next) {
			h.seen.in.Add(1)
		}
		switch {
		case s.next.Depth > 0:
			h.seen.node.Add(1)
		case s.next.Size > dir.InlineSize:
			h.seen.leaf.Add(1)
		case s.next.Size > 0:
			h.seen.inline.Add(1)
		}
		old, next := leavesIn(h.f.t, h.f.dirs, s.old), leavesIn(h.f.t, h.f.dirs, s.next)
		h.seen.splits.Add(under(next, old))
		h.seen.joins.Add(under(old, next))
	}
}

// movePoint takes the point one step on. Most points check that their end does not raise the charge.
// After the others, steps and a seal can come before LetGo has ended.
func (h *nameHistory) movePoint() {
	f, rng := h.f, h.rng
	f.t.Helper()
	p := f.running
	switch {
	case p == nil:
		if p = f.seal(); p != nil {
			p.between = func() {
				if rng.IntN(6) == 0 {
					h.do()
				}
			}
		}
	case !p.built:
		if rng.IntN(5) == 0 {
			_, err := f.pointByMany(p.z)
			f.must(err)
		}
		p.make()
	case rng.IntN(4) == 0:
		h.seen.back.Add(1)
		if rng.IntN(4) == 0 {
			p.giveBack()
		} else {
			f.giveBackLow(p)
		}
	default:
		if rng.IntN(4) == 0 {
			p.end()
		} else {
			f.endLow(p)
		}
		h.count(p)
	}
}

// TestRandomNames covers ADR 0068 §1, §3, §8, §13 and §14, tests 2 and 13, for directories: random
// steps over directories of 0 to 1,500 names, with records and data beside them. Each point gets
// only held blocks, and its end does not raise the charge.
func TestRandomNames(t *testing.T) {
	count := nameHistories
	if testing.Short() {
		count = nameGroups
	}
	file := build(t, fullModel(slot, 20*slot))
	var all nameSeen
	t.Run("all", func(t *testing.T) {
		for group := range nameGroups {
			t.Run(fmt.Sprintf("group %d", group), func(t *testing.T) {
				t.Parallel()
				for id := group; id < count; id += nameGroups {
					f := newFilesystem(t, slot, map[inode.Number]*builtFile{fileA: file})
					f.name = fmt.Sprintf("seed %d, history %d", namesSeed, id)
					f.letsGoFirst = true
					h := &nameHistory{f: f, rng: rand.New(rand.NewPCG(namesSeed, uint64(id))), dirs: []inode.Number{dirA, dirB, at(2, 0)},
						target: map[inode.Number]int{dirA: 2, dirB: 500, at(2, 0): 1500, smallDir: fewNames}, seen: &all}
					f.stockDirs("", map[inode.Number][]string{dirA: nil, dirB: longNames(dir.Whole(), 5), at(2, 0): longNames(dir.Whole(), 300),
						smallDir: nil})
					f.quiet = true
					for i := range 100 {
						if i%6 == 5 {
							f.verify(false)
						}
						switch k := h.rng.IntN(20); {
						case k < 11:
							h.do()
						case k < 19:
							h.movePoint()
						default:
							f.letGo()
						}
					}
					f.settle()
				}
			})
		}
	})
	t.Logf("seed %d, %d histories: %d points, %d given back, %d directories in the record, %d with one leaf, %d with a node, %d splits, %d joins, "+
		"%d from the record to a leaf, %d back", namesSeed, count, all.points.Load(), all.back.Load(), all.inline.Load(), all.leaf.Load(),
		all.node.Load(), all.splits.Load(), all.joins.Load(), all.out.Load(), all.in.Load())
	for what, n := range map[string]*atomic.Int64{"a point": &all.points, "a point that is given back": &all.back,
		"a directory in its record": &all.inline, "a directory with one leaf": &all.leaf, "a directory with a node": &all.node,
		"a split": &all.splits, "a join": &all.joins, "a directory that went from its record to one leaf": &all.out,
		"a directory that went from one leaf to its record": &all.in} {
		if n.Load() == 0 && !t.Failed() {
			t.Errorf("seed %d: no history had %s, so the test shows too little (ADR 0068 §14, test 2)", namesSeed, what)
		}
	}
}

// TestHeldIsEnoughForNames covers ADR 0068 §3 and §14, test 2: two removals in two leaves, of which
// only both together let the leaves join. The point must find both held.
func TestHeldIsEnoughForNames(t *testing.T) {
	names := halvesOf(3, 239)
	a, b := unlink(dirA, names[0]), unlink(dirA, names[100])
	for _, tc := range []struct {
		name           string
		before, during []op // each is a step
		fails          bool
		sealsFirst     bool // the next seal comes before LetGo
		after          []op
	}{
		{name: "in two steps", after: []op{a, b}},
		{name: "one before a seal, and one after it", before: []op{a}, during: []op{b}},
		{name: "one before a seal, and one after it, and the next seal before LetGo", before: []op{a}, during: []op{b}, sealsFirst: true},
		{name: "the other one first", before: []op{b}, during: []op{a}},
		{name: "one before a seal, and one after the point ended", before: []op{a}, after: []op{b}},
		{name: "one before a seal, and one after the point failed", before: []op{a}, fails: true, after: []op{b}},
		{name: "one before a seal, one after it, and the point fails", before: []op{a}, during: []op{b}, fails: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := withDirs(t, "", map[inode.Number][]string{dirA: names})
			if n := len(f.leavesOf(dirA)); n != 2 {
				f.fatal("the directory has %d leaves, and the case needs 2 (ADR 0066 §3)", n)
			}
			do := func(steps []op) {
				for _, o := range steps {
					f.do(o)
				}
			}
			do(tc.before)
			if p := f.seal(); p != nil {
				do(tc.during)
				p.make()
				if tc.fails {
					p.giveBack()
				} else {
					p.end()
				}
				if !tc.sealsFirst {
					f.letGoAll()
				}
			}
			do(tc.after)
			f.point()
			if n := len(f.leavesOf(dirA)); n != 1 {
				f.fatal("the directory has %d leaves after the last point, want 1, since 240 entries fit in it (ADR 0066 §3)", n)
			}
			f.settle()
		})
	}
}

// TestEmptiedHalf covers ADR 0068 §3, §13 and §14, test 2: one half of the hashes is emptied in the
// sealed set, and a name comes into it in the live one. The leaf of the other half is full. The
// removal needs that leaf, and the new name does not ask for it.
func TestEmptiedHalf(t *testing.T) {
	names := halvesOf(3, 240)
	removals := []op{unlink(dirA, names[0]), unlink(dirA, names[1]), unlink(dirA, names[2])}
	setup := func(t *testing.T) (*filesystem, op) {
		f := withDirs(t, "", map[inode.Number][]string{dirA: names})
		leaves := f.leavesOf(dirA)
		if len(leaves) != 2 || leaves[1].Sum.Bytes != dir.LeafBytes {
			f.fatal("the directory has the leaves %+v, and the case needs two, with a full second one (ADR 0066 §3)", leaves)
		}
		return f, link(dirA, longName(9, 0), f.newNumber())
	}
	for _, fails := range []bool{false, true} {
		for _, sealsFirst := range []bool{false, true} {
			t.Run(fmt.Sprintf("the point fails: %v, the next seal comes before LetGo: %v", fails, sealsFirst), func(t *testing.T) {
				f, creation := setup(t)
				f.do(removals...)
				p := f.seal()
				f.do(creation)
				p.make()
				if fails {
					p.giveBack()
				} else {
					p.end()
				}
				if !sealsFirst {
					f.letGoAll()
				}
				f.point()
				f.settle()
			})
		}
	}

	// LetGo judges the sealed set with the changes of that set alone. With those of both sets, the
	// full leaf would seem to be needed no more.
	t.Run("a seal between End and LetGo, and the new name after that", func(t *testing.T) {
		f, creation := setup(t)
		f.do(f.touchFile())
		p := f.seal()
		f.do(removals...)
		p.end()
		p = f.seal()
		f.do(creation)
		f.letGoAll()
		p.end()
		f.point()
		f.settle()
	})
}

// TestTwoCallsAndOneName covers ADR 0068 §2 and §3: Apply runs the step again on the state of that
// moment, so the second of two creations of one name sees the first. A name of the same hash
// takes the next cookie.
func TestTwoCallsAndOneName(t *testing.T) {
	for _, seals := range []bool{false, true} {
		t.Run(fmt.Sprintf("with a seal between them: %v", seals), func(t *testing.T) {
			f := withDirs(t, "", map[inode.Number][]string{dirA: append(longNames(dir.Whole(), 10), longName(99, 0))})
			name := longName(1000, 0)
			first := f.call(link(dirA, name, f.newNumber()))
			f.must(first.prepare())
			n := f.newNumber()
			second := f.newCall(func(s *change.Step) error {
				_, isThere, err := s.Lookup(dirA, name)
				switch {
				case err != nil:
					return err
				case isThere:
					return errOwn
				}
				return s.Link(dirA, name, n, vfs.TypeReg)
			})
			second.room = muchRoom
			f.must(second.prepare())
			f.finish(first)
			if seals {
				f.seal()
			}
			f.still("the second creation of one name", func() {
				_, err := second.apply()
				f.wantErr("a creation of a name that came after its look", err, errOwn)
				second.drop()
			})

			// The harness knows the cookie: the lowest free one of the hash at the moment of Apply.
			late := f.call(link(dirA, longName(99, 1), f.newNumber()))
			f.must(late.prepare())
			f.do(link(dirA, longName(99, 2), f.newNumber()), link(dirA, longName(1000, 1), f.newNumber()))
			if seals {
				f.running.end()
				f.seal()
			}
			f.finish(late)
			f.do(link(dirA, longName(99, 3), f.newNumber()))
			f.settle()
		})
	}
}

// TestLetGoOfNames covers ADR 0068 §3, Letting go: it drops the blocks of a directory that no
// changed name needs. A step that had counted on one asks for it again.
func TestLetGoOfNames(t *testing.T) {
	names := halvesOf(20, 230)
	f := withDirs(t, "", map[inode.Number][]string{dirA: names})
	f.do(link(dirA, longName(5, 0), f.newNumber()))
	p := f.seal()
	f.do(link(dirA, names[100], f.newNumber()))
	p.end()
	leaves := f.leavesOf(dirA)
	if len(leaves) != 2 {
		f.fatal("the directory has %d leaves, and the case needs 2 (ADR 0066 §3)", len(leaves))
	}
	low, high, node := leaves[0].Ref, leaves[1].Ref, block.Ref{Kind: seal.KindIndirect, Name: f.dirRoot(dirA).Name}

	c := f.call(link(dirA, names[3], f.newNumber()))
	c.room = muchRoom
	f.must(c.prepare())
	if c.fetches != 0 {
		f.fatal("a step just after End fetches %d blocks, want none, since the live set has all new blocks (ADR 0068 §3)", c.fetches)
	}
	f.letGoAll()

	// The top node has 16 + 2 * 52 = 120 bytes.
	const nodes = 8*120 + kib + 120 + kib
	f.wantCharges("after LetGo", dirCharge+longReplaced+2*inodeCharge+leafCharge(230)+nodes, 0)
	f.finish(c)
	if c.asks[low] != 1 || c.asks[high] != 0 || c.asks[node] != 0 {
		f.fatal("the step asks %d, %d and %d times for its leaf, the other leaf and the node, want 1, 0 and 0, since only its leaf was let go of "+
			"(ADR 0068 §3)", c.asks[low], c.asks[high], c.asks[node])
	}
	f.settle()
}

// TestEmptyBlockOfNames covers ADR 0068 §13: Got takes a nil slice as an empty block, and the next
// look judges it.
func TestEmptyBlockOfNames(t *testing.T) {
	for _, tc := range []struct {
		name   string
		names  []string
		isNode bool
	}{
		{"the only leaf", longNames(dir.Whole(), 10), false},
		{"a leaf below a node", halvesOf(20, 230), false},
		{"a node", halvesOf(20, 230), true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := withDirs(t, "", map[inode.Number][]string{dirA: tc.names})
			r := f.leavesOf(dirA)[0].Ref
			if tc.isNode {
				r = block.Ref{Kind: seal.KindIndirect, Name: f.dirRoot(dirA).Name}
			}
			o := link(dirA, longName(5, 0), f.newNumber())
			l := f.loss(r)
			f.still("a step on "+tc.name+", which is empty", func() {
				l.breaks(isEmpty)
				c := f.call(o)
				c.room = muchRoom
				for isAsked := false; !isAsked; {
					err := c.look()
					if !errors.Is(err, change.ErrAgain) {
						f.fatal("Look = %v before a look that asks for %v, want ErrAgain (ADR 0068 §3)", err, r)
					}
					isAsked = slices.Contains(c.need.Refs(), r)
					f.must(c.handle(err))
				}
				err := c.look()
				c.drop()
				l.repair()
				f.wantBadNames("the look after the fetch of an empty block", err, r, 0)
			})
			f.do(o)
			f.settle()
		})
	}
}

// wrongHash is a leaf of this range with these entries, in which the cookie of the middle one has the
// next hash. Its sums are right.
func wrongHash(t testing.TB, r dir.Range, entries []dir.Entry) []byte {
	t.Helper()
	entries = slices.Clone(entries)
	entries[len(entries)/2].Cookie += 1 << 7
	p, err := dir.EncodeLeaf(r, entries)
	if err != nil {
		t.Fatalf("EncodeLeaf of a leaf with a wrong hash = %v, want nil, since it does not judge hashes (ADR 0066 §11)", err)
	}
	return p
}

// swapLeaf makes a point store a leaf with a wrong hash as the only block of a directory. The test
// then forgets the names of that directory. It makes the trees, and returns the Ref of the leaf.
func (f *filesystem) swapLeaf(p *point, d inode.Number) block.Ref {
	f.t.Helper()
	var bad block.Ref
	p.swap = func(n inode.Number, root dir.Root, blocks []tree.Block) (dir.Root, []tree.Block) {
		if n != d {
			return root, blocks
		}
		plaintext := wrongHash(f.t, dir.Whole(), p.names[d].sorted())
		if len(blocks) != 1 || len(blocks[0].Plaintext) != len(plaintext) {
			f.fatal("the point makes %d blocks for the directory %d, and the case needs one leaf (ADR 0066 §3)", len(blocks), d)
		}
		bad = refOf(seal.KindDirent, plaintext)
		root.Name = bad.Name
		return root, []tree.Block{{Ref: bad, Plaintext: plaintext}}
	}
	p.make()
	if bad == (block.Ref{}) {
		f.fatal("Dirs leaves out the directory %d (ADR 0068 §13)", d)
	}
	delete(p.names, d)
	delete(f.names, d)
	delete(f.below, d)
	return bad
}

// TestDamagedNames covers ADR 0068 §3, §13 and §14, test 3: a step on a directory with a bad leaf
// gives the error of that leaf, and has changed nothing.
func TestDamagedNames(t *testing.T) {
	for _, tc := range []struct {
		name  string
		names []string
	}{{"the only leaf", longNames(dir.Whole(), 10)}, {"a leaf below a node", halvesOf(20, 230)}} {
		for _, isHash := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s, with a wrong hash: %v", tc.name, isHash), func(t *testing.T) {
				f := withDirs(t, "", map[inode.Number][]string{dirA: tc.names, dirB: nil})
				leaf := f.leavesOf(dirA)[0]
				entries := f.names[dirA].sorted()[:leaf.Sum.Count]
				rule := dir.Rule(0)
				var bad []byte
				if isHash {
					bad, rule = wrongHash(t, leaf.Range, entries), dir.RuleHash
				} else {
					var err error
					bad, err = dir.EncodeLeaf(leaf.Range, entries[1:])
					f.must(err)
				}
				l := f.loss(leaf.Ref)
				for _, o := range []op{link(dirA, longName(5, 0), f.newNumber()), unlink(dirA, tc.names[0])} {
					f.still(o.String(), func() {
						f.store.replace(leaf.Ref, bad)
						_, err := f.call(o).run()
						l.repair()
						f.wantBadNames(o.String(), err, leaf.Ref, rule)
					})
					f.do(link(dirB, longName(f.counter, 0), f.newNumber()))
				}
				f.settle()
			})
		}
	}

	// The live set got the leaf from the point, and nobody has judged its names.
	t.Run("a wrong hash that comes with made", func(t *testing.T) {
		names := longNames(dir.Whole(), 9)
		f := withDirs(t, "", map[inode.Number][]string{dirA: nil})
		f.quiet = true
		f.do(f.linkAll(dirA, names)...)
		p := f.seal()
		bad := f.swapLeaf(p, dirA)
		p.bareEnd()
		for _, o := range []op{link(dirA, longName(5, 0), f.newNumber()), unlink(dirA, names[1]), unlink(dirA, names[7])} {
			f.still(o.String(), func() {
				c := f.call(o)
				_, err := c.run()
				f.wantBadNames(o.String(), err, bad, dir.RuleHash)
				if c.asks[bad] != 0 {
					f.fatal("%v fetches the leaf, and the case needs it from End (ADR 0068 §3)", o)
				}
			})
		}
	})
}

// TestNameInBothSets covers ADR 0068 §13: the changes of a set are by cookie, and count from what the
// set below it leaves. The harness checks the cookies, the views, and Dirs of the next set.
func TestNameInBothSets(t *testing.T) {
	const hash = 5000
	a, b, c := longName(hash, 0), longName(hash, 1), longName(hash, 2)
	for _, tc := range []struct {
		name         string
		sealed, live func(f *filesystem, n, m inode.Number) []op // n and m are the stored numbers of a and b
		stored, back int                                         // the live Counts after End, and after GiveBack
	}{
		{"made again as it was",
			func(_ *filesystem, _, _ inode.Number) []op { return []op{unlink(dirA, a)} },
			func(_ *filesystem, n, _ inode.Number) []op { return []op{link(dirA, a, n)} }, 2, 1},
		{"made again with another number",
			func(_ *filesystem, _, _ inode.Number) []op { return []op{unlink(dirA, a)} },
			func(f *filesystem, _, _ inode.Number) []op { return []op{link(dirA, a, f.newNumber())} }, 2, 2},
		{"another name takes the cookie",
			func(_ *filesystem, _, _ inode.Number) []op { return []op{unlink(dirA, a)} },
			func(f *filesystem, _, _ inode.Number) []op { return []op{link(dirA, c, f.newNumber())} }, 2, 2},
		{"two names change their places",
			func(_ *filesystem, _, _ inode.Number) []op { return []op{unlink(dirA, a), unlink(dirA, b)} },
			func(_ *filesystem, n, m inode.Number) []op { return []op{link(dirA, b, m), link(dirA, a, n)} }, 3, 3},
		{"a new name goes again",
			func(f *filesystem, _, _ inode.Number) []op { return []op{link(dirA, c, f.newNumber())} },
			func(_ *filesystem, _, _ inode.Number) []op { return []op{unlink(dirA, c)} }, 2, 1},
		{"a name gets its number back",
			func(f *filesystem, _, _ inode.Number) []op { return []op{link(dirA, a, f.newNumber())} },
			func(_ *filesystem, n, _ inode.Number) []op { return []op{link(dirA, a, n)} }, 2, 1},
	} {
		for _, fails := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s, the point fails: %v", tc.name, fails), func(t *testing.T) {
				f := withDirs(t, "", map[inode.Number][]string{dirA: append(longNames(dir.Whole(), 8), a, b)})
				entries := f.names[dirA].entries
				n, m := inode.Number(entries[hash<<7].Number), inode.Number(entries[hash<<7+1].Number)
				f.do(tc.sealed(f, n, m)...)
				p := f.seal()
				f.do(tc.live(f, n, m)...)
				p.make()
				if fails {
					p.giveBack()
					f.wantCounts("after the giving back", tc.back, 0)
				} else {
					p.end()
					f.wantCounts("after the end of the point", tc.stored, 0)
				}
				f.settle()
			})
		}
	}
}

// TestViewDir covers ViewDir (ADR 0068 §13): pages, More, and names that both sets changed. The Old
// of a change is what the stored root has.
func TestViewDir(t *testing.T) {
	names := longNames(dir.Whole(), 12)
	f := withDirs(t, "", map[inode.Number][]string{dirA: names[:6], dirB: nil})
	stored := func(i int) inode.Number {
		e, _ := newOverlay(f.below[dirA]).find(names[i])
		return inode.Number(e.Number)
	}
	check := func(when string, count int) {
		t.Helper()
		want := differences(f.below[dirA], f.names[dirA])
		if len(want) != count {
			f.fatal("%s: the test has %d changed names, and the case needs %d", when, len(want), count)
		}
		for _, most := range []int{1, 3, count, count + 1, 1000} {
			_, got, err := f.readNames(f.sets, dirA, most)
			f.must(err)
			if !slices.Equal(got, want) {
				f.fatal("%s: ViewDir in pages of %d gives %d changes, want %d, or others (ADR 0068 §13)", when, most, len(got), len(want))
			}
		}
		page := func(after uint64, most, first, end int) {
			t.Helper()
			v := f.sets.ViewDir(dirA, after, most)
			if !slices.Equal(v.Changes, want[first:end]) || v.More != (end < count) {
				f.fatal("%s: ViewDir after %#x with at most %d gives %d changes and More %v, want those from %d to %d of %d (ADR 0068 §13)", when, after,
					most, len(v.Changes), v.More, first, end, count)
			}
		}
		page(want[1].Cookie, 2, 2, 4)
		page(want[2].Cookie-1, 2, 2, 4)
		page(want[count-3].Cookie, 2, count-2, count)
		page(want[count-1].Cookie, 2, count, count)
		page(dir.LastCookie, 5, count, count)
	}
	f.do(unlink(dirA, names[0]), unlink(dirA, names[1]), link(dirA, names[2], f.newNumber()), link(dirA, names[6], f.newNumber()),
		link(dirA, names[7], f.newNumber()), link(dirA, names[8], f.newNumber()), link(dirA, names[11], f.newNumber()))
	check("in the live set", 7)
	p := f.seal()
	check("in the sealed set", 7)

	// 0 comes back as it was, and 7 and 11 go again, so they are no changes. 1, 2 and 6 change again. 11
	// has the highest cookie, so nothing is after the last change, and More must not count it.
	f.do(link(dirA, names[0], stored(0)), unlink(dirA, names[7]), link(dirA, names[1], f.newNumber()), link(dirA, names[2], f.newNumber()),
		unlink(dirA, names[3]), link(dirA, names[6], f.newNumber()), link(dirA, names[9], f.newNumber()), unlink(dirA, names[11]))
	check("in both sets", 6)
	p.end()
	check("after the end of the point", 8)
	p = f.seal()
	f.do(link(dirA, names[10], f.newNumber()))
	p.giveBack()
	check("after a giving back", 9)

	f.do(link(dirB, "alpha", f.newNumber()))
	f.seal()
	f.do(unlink(dirB, "alpha"), free(dirB, inode.Root))
	if v := f.sets.ViewDir(dirB, 0, 10); !v.IsGone || len(v.Changes) != 0 || v.More {
		f.fatal("ViewDir of a freed directory has IsGone %v, %d changes and More %v, want true, none and false (ADR 0068 §13)", v.IsGone,
			len(v.Changes), v.More)
	}
	f.settle()
}

// TestChargeOfALeafInBothSets covers ADR 0068 §8 and §13 by hand: who pays for an old leaf, and for
// what replaces it.
func TestChargeOfALeafInBothSets(t *testing.T) {
	const file = objectCharge + inodeCharge // a changed record of a file, and the new block of the inode file
	ten := longNames(dir.Whole(), 10)

	t.Run("both sets change a name in it", func(t *testing.T) {
		const live = dirCharge + longLinked + inodeCharge
		for _, fails := range []bool{false, true} {
			f := withDirs(t, "", map[inode.Number][]string{dirA: ten})
			f.costs(live+inodeCharge+leafCharge(10), link(dirA, longName(5, 0), f.newNumber()))
			p := f.seal()
			f.costs(live+leafLength(10)+kib, link(dirA, longName(6, 0), f.newNumber()))
			f.wantCharges("after a change in both sets", live+leafLength(10)+kib, live+inodeCharge+leafCharge(10))
			if fails {
				p.giveBack()
				f.wantCharges("after the giving back", live+longLinked+inodeCharge+leafCharge(10), 0)
			} else {
				p.end()
				f.letGoAll()
				f.wantCharges("after End and LetGo", live+inodeCharge+leafCharge(11), 0)
			}
			f.settle()
		}
	})
	t.Run("only the sealed set needs it", func(t *testing.T) {
		f := withDirs(t, "", map[inode.Number][]string{dirA: ten})
		f.do(link(dirA, longName(5, 0), f.newNumber()))
		p := f.seal()
		f.costs(file, f.touchFile())
		p.end()

		// The live set has both blocks of the inode file and both leaves, until LetGo.
		f.wantCharges("after End", file+2*inodeCharge+leafLength(10)+kib+leafLength(11)+kib, 0)
		f.letGoAll()
		f.wantCharges("after LetGo", file+inodeCharge, 0)
		f.settle()
	})
	t.Run("only the live set needs a leaf that the sealed one holds", func(t *testing.T) {
		const own = dirCharge + longReplaced + inodeCharge
		names := longNames(dir.Whole(), 240)
		for _, fails := range []bool{false, true} {
			f := withDirs(t, "", map[inode.Number][]string{dirA: nil})
			f.do(f.linkAll(dirA, names)...)
			p := f.seal()
			f.do(f.touchFile())
			p.end()
			p = f.seal()

			// The sealed set holds two blocks of the inode file and the leaf.
			held := leafLength(240) + kib
			f.wantCharges("after a seal before LetGo", 0, file+2*inodeCharge+held)
			step := own + 143_616
			f.costs(step, link(dirA, names[50], f.newNumber()))
			f.wantCharges("after a change of a name in that leaf", step, file+2*inodeCharge+held)
			f.letGoAll()
			f.wantCharges("after LetGo", step, file+inodeCharge+held)
			if fails {
				p.giveBack()
				f.wantCharges("after the giving back", objectCharge+own+inodeCharge+leafCharge(240), 0)
			} else {
				p.end()
				f.wantCharges("after End", own+2*inodeCharge+leafCharge(240), 0)
				f.letGoAll()
				f.wantCharges("after End and LetGo", own+inodeCharge+leafCharge(240), 0)
			}
			f.settle()
		}
	})
	t.Run("a leaf that the last point made", func(t *testing.T) {
		const own = dirCharge + longLinked + inodeCharge
		names := longNames(dir.Whole(), 239)
		for _, hasStep := range []bool{false, true} {
			f := withDirs(t, "", map[inode.Number][]string{dirA: nil})
			f.do(f.linkAll(dirA, names)...)
			p := f.seal()
			f.costs(own, link(dirA, longName(5, 0), f.newNumber()))
			p.end()
			p = f.seal()
			f.wantCharges("after a seal before LetGo", 0, own+2*inodeCharge+66_287)
			live, rest := int64(0), int64(0)
			if hasStep {
				rest = dirCharge + longReplaced + inodeCharge
				live = rest + 143_022
				f.costs(live, link(dirA, names[50], f.newNumber()))
				f.wantCharges("after a change of a name in that leaf", live, own+2*inodeCharge+66_287)
				rest += 66_287
			}
			f.letGoAll()
			f.wantCharges("after LetGo", rest, own+inodeCharge+209_309)
			p.end()
			f.settle()
		}
	})
}

// TestLookupAvoidsANumber covers ADR 0065 §6 and ADR 0068 §13: a Lookup that gives an entry with a
// free record, and Object of that number in the same run, do what Avoid does. Nothing else does.
func TestLookupAvoidsANumber(t *testing.T) {
	setup := func(t *testing.T) *filesystem {
		f := stocked(t, used20())
		f.letsGoFirst = true
		return f
	}
	ask := func(f *filesystem, step func(s *change.Step) error) {
		f.t.Helper()
		_, err := f.newCall(step).run()
		f.must(err)
	}
	object := func(s *change.Step) error {
		_, isThere, err := s.Object(21)
		if isThere {
			return errOwn
		}
		return err
	}
	ghost := func(s *change.Step) error {
		e, isThere, err := s.Lookup(inode.Root, "ghost")
		if err == nil && (!isThere || e.Number != 21) {
			return errOwn
		}
		return err
	}
	t.Run("Lookup and Object in one run", func(t *testing.T) {
		f := setup(t)
		f.do(link(inode.Root, "ghost", 21))
		ask(f, func(s *change.Step) error {
			if err := ghost(s); err != nil {
				return err
			}
			return object(s)
		})
		f.avoided[21] = true
		f.wantNumber("after the Lookup of an entry with the free record 21", f.born(inode.Root), 22)
		f.do(unlink(inode.Root, "ghost"))
		f.point()
		f.letGoAll()
		f.wantNumber("after a point without that entry", f.born(inode.Root), 23)
		f.settle()
	})
	t.Run("Object alone, and Lookup in another run", func(t *testing.T) {
		f := setup(t)
		f.do(link(inode.Root, "ghost", 21))
		ask(f, object)
		ask(f, ghost)
		ask(f, object)
		f.wantNumber("after Object and Lookup in runs of their own", f.born(inode.Root), 21)
		f.settle()
	})
	t.Run("a stored object that the same step frees", func(t *testing.T) {
		f := setup(t)
		f.do(link(inode.Root, "old", 5))
		f.point()
		f.do(lookup(inode.Root, "old"), unlink(inode.Root, "old"), free(5, inode.Root))
		f.point()
		f.wantNumber("after the removal was stored", f.born(inode.Root), 5)
		f.settle()
	})
	t.Run("an object that the same step makes and frees", func(t *testing.T) {
		f := setup(t)
		n := f.born(inode.Root, link(inode.Root, "new", created), lookup(inode.Root, "new"), unlink(inode.Root, "new"), free(created, inode.Root))
		f.point()
		f.wantNumber("after the set of that step was stored", f.born(inode.Root), n)
		f.settle()
	})
}

// TestSteadyNames covers ADR 0068 §3 and §14, test 2: the held blocks of a directory do not grow over
// 1,000 points. The sizes repeat after 10 points, so the charge does too. No number of an entry comes
// again, so each new leaf is another block, and one that is not let go of adds to the charge.
func TestSteadyNames(t *testing.T) {
	t.Parallel()
	points := 1000
	if testing.Short() {
		points = 150
	}
	names := halvesOf(20, 230)
	f := withDirs(t, "", map[inode.Number][]string{dirA: names, dirB: {"alpha"}})
	f.quiet, f.forget = true, true
	most := int64(0)
	for i := range points {
		if i%50 == 0 {
			f.verify(false)
			f.history = nil
		}
		at := i % 10
		number := firstLinked + 10_000 + inode.Number(10*i)
		f.do(link(dirA, names[at], number), link(dirB, "alpha", number+1))
		p := f.seal()
		f.do(link(dirA, names[19-at], number+2))
		if at == 7 {
			f.do(link(dirA, names[100], number+3))
		}
		p.end()
		f.letGoAll()
		live, sealed := f.charge()
		if sealed != 0 {
			f.fatal("point %d: the sealed set is charged %d after its end, want 0 (ADR 0068 §8)", i, sealed)
		}
		if i < 60 {
			most = max(most, live)
		} else if live > most {
			f.fatal("point %d: the live set is charged %d after LetGo gave false, and at most %d in the first 60 points, want no growth "+
				"(ADR 0068 §3)", i, live, most)
		}
	}
	f.settle()
}

// TestLossOfNamesAfterTheCall covers ADR 0068 §3 and §14, test 2: every old block that a step asked
// for is lost after the call, and the point is stored.
func TestLossOfNamesAfterTheCall(t *testing.T) {
	for _, tc := range []struct {
		name  string
		names []string
		step  func(names []string, n inode.Number) op
		asks  int // with the block of the inode file
	}{
		{"a name below a node", halvesOf(20, 230), func(_ []string, n inode.Number) op { return link(dirA, longName(5, 0), n) }, 3},
		{"a join", halvesOf(2, 239), func(names []string, _ inode.Number) op { return unlink(dirA, names[0]) }, 4},
		{"a split", longNames(dir.Whole(), 240), func(_ []string, n inode.Number) op { return link(dirA, longName(5, 0), n) }, 2},
		{"back into the record", longNames(dir.Whole(), 1), func(names []string, _ inode.Number) op { return unlink(dirA, names[0]) }, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := withDirs(t, "", map[inode.Number][]string{dirA: tc.names})
			o := tc.step(tc.names, f.newNumber())
			c := f.call(o)
			f.note("a step: %v", o)
			f.finish(c)
			if len(c.asks) != tc.asks {
				f.fatal("the step asks for %d old blocks, want %d (ADR 0068 §13)", len(c.asks), tc.asks)
			}
			p := f.seal()
			for r := range c.asks {
				f.note("%v is lost", r)
				f.store.drop(r)
			}
			p.end()
			f.settle()
		})
	}
}

// TestFreedDirectory covers ADR 0068 §13: a freed directory keeps no names, wherever the removals of
// its names are. LetGo needs none of its blocks, and the point finds all others.
func TestFreedDirectory(t *testing.T) {
	names := longNames(dir.Whole(), 11)
	setup := func(t *testing.T) (*filesystem, *point) {
		f := withDirs(t, "", map[inode.Number][]string{dirA: names, dirB: nil})
		f.do(linkAs(dirB, "child", dirA, vfs.TypeDir))
		f.point()
		f.letGoAll()
		if leaves := f.leavesOf(dirA); len(leaves) != 1 || f.lengthOf(leaves[0].Ref) != 3_019 {
			f.fatal("the directory has the leaves %+v, and the case needs one of 3,019 bytes (ADR 0066 §3)", leaves)
		}
		f.do(f.touchFile())
		p := f.seal()
		for _, name := range names {
			f.do(unlink(dirA, name))
		}
		return f, p
	}
	remove := func(f *filesystem) {
		f.do(unlink(dirB, "child"))
		f.do(free(dirA, dirB))
	}

	// Two objects and the name in the parent.
	const kept = 3
	finish := func(f *filesystem) {
		f.t.Helper()
		f.letGoAll()
		f.point()
		f.letGoAll()
		f.wantCharges("at the end", 0, 0)
		f.settle()
	}
	t.Run("the names and the directory go in one set", func(t *testing.T) {
		f, p := setup(t)
		remove(f)
		f.wantCounts("after the Free", kept, 1)
		p.end()
		f.letGoAll()
		f.wantCharges("after LetGo, with no block of the directory", 138_245, 0)
		finish(f)
	})
	t.Run("the names are in the sealed set, and it is given back", func(t *testing.T) {
		f, p := setup(t)
		p.end()
		p = f.seal()
		remove(f)
		f.wantCounts("after the Free", kept, 1+len(names))
		p.giveBack()
		f.wantCounts("after the giving back", kept, 0)
		finish(f)
	})
	t.Run("the names are given back, and then the directory goes", func(t *testing.T) {
		f, p := setup(t)
		p.end()
		f.seal().giveBack()
		f.wantCounts("after the giving back", 1+len(names), 0)
		remove(f)
		f.wantCounts("after the Free", kept, 0)
		finish(f)
	})
}

// TestLostBlockOfNames covers ADR 0068 §3, §13 and §14, test 3: a block of a directory that is lost
// before the call ends it with the error that Lost was given, also while the call holds a number.
func TestLostBlockOfNames(t *testing.T) {
	const theLeaf, theNode, theOther = 0, 1, 2
	for _, tc := range []struct {
		name      string
		low, high int // the names in each half
		lost      int
		isCreate  bool
	}{
		{"Unlink, a leaf on the way", 5, 239, theLeaf, false},
		{"Unlink, a node on the way", 5, 239, theNode, false},
		{"Unlink, a neighbour of a join", 2, 239, theOther, false},
		{"Unlink, the block beside a half that it empties", 1, 240, theOther, false},
		{"Create and Link, a leaf on the way", 5, 239, theLeaf, true},
		{"Create and Link, a node on the way", 5, 239, theNode, true},
	} {
		for _, fault := range []string{isMissing, storeFails} {
			t.Run(tc.name+", "+fault, func(t *testing.T) {
				names := halvesOf(tc.low, tc.high)
				f := withDirs(t, "", map[inode.Number][]string{dirA: names, dirB: nil})
				leaves := f.leavesOf(dirA)
				if len(leaves) != 2 {
					f.fatal("the directory has %d leaves, and the case needs 2 (ADR 0066 §3)", len(leaves))
				}
				l := f.loss([]block.Ref{leaves[0].Ref, {Kind: seal.KindIndirect, Name: f.dirRoot(dirA).Name}, leaves[1].Ref}[tc.lost])
				ops := []op{unlink(dirA, names[0])}
				if tc.isCreate {
					ops = []op{create(dirA, newFile()), link(dirA, longName(5, 0), created)}
				}
				f.still("a step that needs the block", func() {
					l.breaks(fault)
					_, err := f.call(ops...).run()
					l.repair()
					if err != l.err {
						f.fatal("the step = %v, want the error that Lost was given, unchanged (ADR 0068 §13)", err)
					}
				})
				f.quiet = true
				l.breaks(fault)
				f.do(create(dirB, newFile()), link(dirB, "alpha", created))
				l.repair()
				f.quiet = false
				f.do(ops...)
				f.settle()
			})
		}
	}
}

// TestEndNeverRaisesTheCharge covers ADR 0068 §13 and §14, test 13, in two cases with many new
// leaves, of which each gets one more name during the point.
func TestEndNeverRaisesTheCharge(t *testing.T) {
	finish := func(f *filesystem, p *point, fails bool) {
		f.t.Helper()
		p.make()
		if fails {
			f.giveBackLow(p)
		} else {
			f.endLow(p)
		}
		f.settle()
	}
	for _, fails := range []bool{false, true} {
		t.Run(fmt.Sprintf("long names, the point fails: %v", fails), func(t *testing.T) {
			f := withDirs(t, "", map[inode.Number][]string{dirA: nil})
			f.do(f.linkAll(dirA, longNames(dir.Whole(), 1000))...)
			p := f.seal()
			leaves := f.newLeaves(dirA)
			if len(leaves) < 5 {
				f.fatal("the directory gets %d leaves, want at least 5 for 273,000 bytes (ADR 0066 §3)", len(leaves))
			}
			f.do(f.intoEach(dirA, leaves)...)
			finish(f, p, fails)
		})
		t.Run(fmt.Sprintf("many small leaves, the point fails: %v", fails), func(t *testing.T) {
			dirs := []inode.Number{10, 11, 12}
			var names, more []string
			for bit := 9; bit <= 55; bit++ {
				names = append(names, fmt.Sprintf("#%014x", uint64(1)<<bit))
			}
			for hash := range uint64(234) {
				names = append(names, longName(hash+1, 0))
			}
			for hash := range uint64(7) {
				more = append(more, longName(hash+235, 0))
			}
			f := withDirs(t, "", map[inode.Number][]string{dirs[0]: names, dirs[1]: names, dirs[2]: names})
			for _, d := range dirs {
				if r := f.dirRoot(d); r.Size != 65_433 || r.Depth != 0 {
					f.fatal("the stored directory has %d bytes and the depth %d, and the case needs one leaf of 65,433 (ADR 0066 §3)", r.Size, r.Depth)
				}
				f.do(f.linkAll(d, more)...)
			}
			p := f.seal()
			for _, d := range dirs {
				leaves := f.newLeaves(d)
				if len(leaves) != 49 {
					f.fatal("the directory gets %d leaves, and the case needs 49 (ADR 0066 §3)", len(leaves))
				}
				f.do(f.intoEach(d, leaves)...)
			}
			finish(f, p, fails)
		})
	}
}

// TestJudgementThatFails covers ADR 0068 §13: after a judgement that failed, LetGo goes on with the
// next object, drops nothing, and charges what it could not judge as if the set needed it.
func TestJudgementThatFails(t *testing.T) {
	dirs := []inode.Number{10, 11, 12, 13}
	for _, tc := range []struct {
		name  string
		isBad bool
		want  int64
	}{{"a sound leaf", false, 986_804}, {"a wrong hash", true, 1_053_364}} {
		t.Run(tc.name, func(t *testing.T) {
			f := withDirs(t, "", map[inode.Number][]string{10: nil, 11: nil, 12: nil, 13: nil})
			f.quiet = true
			for _, d := range dirs {
				f.do(f.linkAll(d, longNames(dir.Whole(), 239))...)
			}
			p := f.seal()
			for _, d := range dirs {
				f.do(link(d, longName(5, 0), f.newNumber()))
			}
			if tc.isBad {
				f.swapLeaf(p, dirs[0])
			} else {
				p.make()
			}
			p.bareEnd()
			f.letGoAll()
			f.wantCharges("after LetGo", tc.want, 0)
			f.verify(true)
		})
	}
}

// countingHasher is hasher, and counts the calls.
type countingHasher struct{ calls *atomic.Int64 }

func (h countingHasher) DirHash(name string) uint64 {
	h.calls.Add(1)
	return hasher{}.DirHash(name)
}

// lettingParts calls LetGo until it gives false, and counts how often it gives true.
func (f *filesystem) lettingParts() int {
	f.t.Helper()
	for parts := range 10_000 {
		if !f.letGo() {
			return parts
		}
	}
	f.fatal("LetGo still says that there is more after 10,000 parts (ADR 0068 §3)")
	return 0
}

// TestLetGoCountsNames covers ADR 0068 §13: one hold of LetGo judges at most 1,024 places, names of
// directories included. The directory has two leaves, far below the bound by bytes.
func TestLetGoCountsNames(t *testing.T) {
	const step uint64 = 1 << 56 / 3001
	var names []string
	for i := range uint64(3000) {
		names = append(names, fmt.Sprintf("#%014x", (i+1)*step))
	}
	f := withDirs(t, "", map[inode.Number][]string{dirA: names})
	if n := len(f.leavesOf(dirA)); n != 2 {
		f.fatal("the directory has %d leaves, and the case needs 2, for 99,000 bytes (ADR 0066 §3)", n)
	}
	f.quiet = true
	f.do(f.touchFile())
	p := f.seal()
	for some := range slices.Chunk(names[:2100], 1000) {
		f.do(f.linkAll(dirA, some)...)
	}
	p.make()
	p.bareEnd()
	if parts := f.lettingParts(); parts < 2 {
		f.fatal("LetGo says %d times that there is more, want at least 2 for 2,100 names (ADR 0068 §13)", parts)
	}
	f.settle()
}

// newDirectoryInBlock1 is a filesystem after the end of a point that made a directory with ten names
// of 255 bytes, before LetGo. Block 0 of the inode file is full, so the record of the directory is in
// block 1. A step during the point linked one more name. The new root names each held block: block 0,
// which the point did not change, block 1, the node above both, and the leaf. In every other point the
// old top block of the inode file is held too, and no step can need that one.
func newDirectoryInBlock1(t *testing.T) (*filesystem, inode.Number, []string) {
	t.Helper()
	records := make(map[inode.Number]inode.Record)
	fill(records, 0, 0, inode.PerBlock)
	f := stocked(t, records)
	f.letsGoFirst = true
	names := longNames(dir.Whole(), 10)
	c := f.call(append([]op{create(inode.Root, newDir(inode.Root))}, f.linkAll(created, names)...)...)
	f.finish(c)
	if blockOf(c.made) != 1 {
		f.fatal("the new directory gets the number %d, and the case needs one in block 1 (ADR 0065 §7)", c.made)
	}
	p := f.seal()
	f.do(link(c.made, longName(5, 0), f.newNumber()))
	p.end()
	return f, c.made, names
}

// TestLetGoWithoutASuspect covers ADR 0068 §13: LetGo judges each changed directory, also if steps
// needed all held blocks since End. A Lookup in the new leaf gives it its factor. The part for what
// replaces it comes only when LetGo judges the name that a step linked before End.
func TestLetGoWithoutASuspect(t *testing.T) {
	const (
		file = 5

		// Two objects and one name. Of the inode file, two old blocks and two new ones, and the old node
		// and the new one, with two entries each.
		others = 2*objectCharge + kib + longLinked + 4*inodeCharge + 2*(16+2*40+kib)
	)
	lacks := leafLength(10) + kib
	factor := leafLength(10) + 48*10
	step := func(f *filesystem, d inode.Number, names []string) []op {
		return []op{lookup(d, names[3]), setRecord(file, withMode(f.record(file), 0o700))}
	}
	t.Run("in the live set", func(t *testing.T) {
		f, d, names := newDirectoryInBlock1(t)
		f.costs(objectCharge+inodeCharge+factor, step(f, d, names)...)
		f.wantCharges("before LetGo, without the new part of the leaf", others+leafCharge(10)-lacks, 0)
		f.letGoAll()
		f.wantCharges("after LetGo", others+leafCharge(10), 0)
		f.settle()
	})
	t.Run("in the sealed set, which is given back", func(t *testing.T) {
		f, d, names := newDirectoryInBlock1(t)
		p := f.seal()

		// The live set has no change yet, so the step pays for the new node too.
		f.costs(objectCharge+inodeCharge+nodeCharge(2)+factor, step(f, d, names)...)
		p.giveBack()
		f.wantCharges("before LetGo, without the new part of the leaf", others+leafCharge(10)-lacks, 0)
		f.letGoAll()
		f.wantCharges("after LetGo", others+leafCharge(10), 0)
		f.settle()
	})
}

// TestChargeOfASecondName covers ADR 0068 §8: Charge is what the step adds, so it has no block that the
// live set pays for already, and after a seal only the part that each set pays for itself.
func TestChargeOfASecondName(t *testing.T) {
	f := withDirs(t, "", map[inode.Number][]string{dirA: longNames(dir.Whole(), 10)})
	check := func(when string, name string, want int64) {
		t.Helper()
		c := f.call(link(dirA, name, f.newNumber()))
		c.room = muchRoom
		f.must(c.prepare())
		if got := c.need.Charge(); got != want {
			f.fatal("%s: Charge = %d after a Look that lacks nothing, want %d (ADR 0068 §8)", when, got, want)
		}
		f.finish(c)
		if got := c.after - c.before; got != want {
			f.fatal("%s: Apply raises the live charge by %d, want %d (ADR 0068 §8)", when, got, want)
		}
	}
	f.do(link(dirA, longName(5, 0), f.newNumber()))
	check("a second name in the same leaf", longName(6, 0), longLinked)
	f.seal()
	check("a name in a leaf that the sealed set changed", longName(7, 0), dirCharge+longLinked+inodeCharge+leafLength(10)+kib)
	check("a second one after the seal", longName(8, 0), longLinked)
	f.settle()
}

// TestChargeOfALackedLeaf covers ADR 0068 §8 and §13: a look that lacks a leaf below a node charges it
// with the length and the count that the node says.
func TestChargeOfALackedLeaf(t *testing.T) {
	for _, tc := range []struct {
		name    string
		half    dir.Range
		entries int64
	}{{"a small leaf", lowerHalf, 20}, {"a large leaf", upperHalf, 230}} {
		t.Run(tc.name, func(t *testing.T) {
			f := withDirs(t, "", map[inode.Number][]string{dirA: halvesOf(20, 230)})
			leaves := f.leavesOf(dirA)
			if len(leaves) != 2 {
				f.fatal("the directory has %d leaves, and the case needs 2 (ADR 0066 §3)", len(leaves))
			}
			c := f.call(link(dirA, longName(tc.half.Start+5, 1), f.newNumber()))
			charge := int64(0)
			f.eachLook(c, func() {
				for _, i := range leaves {
					if slices.Contains(c.need.Refs(), i.Ref) && charge == 0 {
						charge = c.need.Charge()
					}
				}
			})

			// The block with the record and the top node of 120 bytes are here by then.
			want := inodeCharge + 8*120 + kib + 2*leafLength(tc.entries) + 48*tc.entries + kib
			if charge != want {
				f.fatal("Charge = %d at the first look that lacks a leaf, want %d (ADR 0068 §8)", charge, want)
			}
			f.finish(c)
			f.settle()
		})
	}
}

// TestLeafIsJudgedOnce covers ADR 0068 §13: judged says that an earlier Missing had a block, and the
// hashes of its names are then left out. So the last look, which has the gate, does not hash a leaf
// that a first look of the call judged.
func TestLeafIsJudgedOnce(t *testing.T) {
	var calls atomic.Int64
	f := newFilesystem(t, slot, nil)
	f.letsGoFirst, f.hasher = true, countingHasher{&calls}
	names := longNames(dir.Whole(), 240)
	f.stockDirs("", map[inode.Number][]string{dirA: names})

	// This step has no Lookup of the harness, which would add hashes.
	o := unlink(dirA, names[50])
	c := f.newCall(stepOf(o))
	c.room = muchRoom
	before := calls.Load()
	f.must(c.prepare())
	if n := calls.Load() - before; n < 240 {
		f.fatal("the looks ask for %d hashes, want at least those of the 240 names of the leaf (ADR 0068 §13)", n)
	}
	before = calls.Load()
	_, err := c.apply()
	f.must(err)
	if n := calls.Load() - before; n >= 10 {
		f.fatal("Apply asks for %d hashes after a look that judged the leaf, want fewer than 10 (ADR 0068 §13)", n)
	}
	f.know(dirA)
	f.change(o)
	f.counter++
	f.dirty = true
	f.settle()
}

// namePair is two names of dirA. Each step of a writer takes one away and makes the other, for the same
// object.
type namePair struct {
	names  [2]string
	number inode.Number
}

// wholeNames reads dirA in one view: the names of that view's own Root, and its changes. Exactly one
// name of each pair must be there, since a view has a step whole or not at all. Raw.
func (f *filesystem) wholeNames(sets *change.Sets, pairs []namePair) (*listing, error) {
	ctx := context.Background()
	v := sets.ViewDir(dirA, 0, 1000)
	raw, err := f.file.Read(ctx, v.Root, dirA)
	if err != nil {
		return nil, fmt.Errorf("the record of %d in the Root of its view: %w (ADR 0068 §1)", dirA, err)
	}
	state, r, err := f.codec.Judge(dirA, &raw)
	if err != nil || state != inode.StateUsed || v.IsNew || v.IsGone || v.More {
		return nil, fmt.Errorf("the record of %d in the Root of its view is %v, %v, and the view has IsNew %v, IsGone %v and More %v (ADR 0068 §13)",
			dirA, state, err, v.IsNew, v.IsGone, v.More)
	}
	l := newListing()
	err = f.dirs.Walk(ctx, r.Dir, func(i dir.Item) (bool, error) {
		for _, e := range i.Entries {
			l.set(e.Cookie, e)
		}
		return true, i.Err
	})
	if err != nil {
		return nil, fmt.Errorf("the stored names of %d: %w (ADR 0066 §11)", dirA, err)
	}
	for _, c := range v.Changes {
		if old := l.entries[c.Cookie]; c.Old != old {
			return nil, fmt.Errorf("a view of %d has the change %+v, and its Root has %+v there (ADR 0068 §13)", dirA, c, old)
		}
		l.set(c.Cookie, c.New)
	}
	if int64(l.bytes) != int64(r.Dir.Size)+v.Bytes || int64(len(l.entries)) != int64(r.Dir.Count)+v.Count {
		return nil, fmt.Errorf("a view of %d has Bytes %d and Count %d over %d and %d, want %d and %d in all (ADR 0068 §13)", dirA, v.Bytes, v.Count,
			r.Dir.Size, r.Dir.Count, l.bytes, len(l.entries))
	}
	for i, w := range pairs {
		_, hasFirst := l.cookies[w.names[0]]
		_, hasSecond := l.cookies[w.names[1]]
		if hasFirst == hasSecond {
			return nil, fmt.Errorf("one view has the names of pair %d: %v and %v, want exactly one, since each step changes both (ADR 0068 §1)", i,
				hasFirst, hasSecond)
		}
	}
	return l, nil
}

// TestNamesAtOnce covers ADR 0068 §1, §2 and §13 under the race detector: writers and readers of one
// directory, points that fail and that are stored, each made by 8 goroutines at once, and LetGo. The
// writers go on until one point was given back beside them, and a later one stored.
func TestNamesAtOnce(t *testing.T) {
	versions := 60
	if testing.Short() {
		versions = 20
	}

	// With so many versions the writers end in any case, also if no point does.
	limit := 50 * versions
	pairs := []namePair{
		{names: [2]string{longName(3, 0), longName(4, 0)}},
		{names: [2]string{longName(5, 0), longName(1<<55+5, 0)}},
		{names: [2]string{longName(1<<55+7, 0), longName(1<<55+9, 0)}},
	}
	names := halvesOf(20, 230)
	for _, w := range pairs {
		names = append(names, w.names[0])
	}
	f := withDirs(t, "", map[inode.Number][]string{dirA: names})
	for i := range pairs {
		e, _ := newOverlay(f.names[dirA]).find(pairs[i].names[0])
		pairs[i].number = inode.Number(e.Number)
	}

	acked := make([]int, len(pairs)) // each has one writer, and the test reads it after that
	wrong := make(chan error, 1)
	var failed atomic.Bool // somebody reported an error
	var enough atomic.Bool // a point was given back, and a later one stored
	report := func(err error) {
		failed.Store(true)
		select {
		case wrong <- err:
		default:
		}
	}
	done := make(chan struct{})
	running := func() bool {
		select {
		case <-done:
			return false
		default:
			return true
		}
	}

	var writers, others sync.WaitGroup
	for i, w := range pairs {
		writers.Add(1)
		go func() {
			defer writers.Done()
			for v := 1; v <= limit && !failed.Load() && (v <= versions || !enough.Load()); v++ {
				c := f.newCall(stepOf(unlink(dirA, w.names[(v-1)%2]), link(dirA, w.names[v%2], w.number)))
				if _, err := c.run(); err != nil {
					report(fmt.Errorf("writer %d, version %d: %w", i, v, err))
					return
				}
				acked[i] = v
			}
		}()
	}
	for range 2 {
		others.Add(1)
		go func() {
			defer others.Done()
			for running() {
				if _, err := f.wholeNames(f.sets, pairs); err != nil {
					report(err)
					return
				}
			}
		}()
	}
	others.Add(2)
	go func() {
		defer others.Done()
		for running() {
			f.sets.LetGo()
			time.Sleep(20 * time.Microsecond)
		}
	}()
	stored, back := 0, 0
	go func() {
		defer others.Done()
		for running() {
			z := f.sets.Seal()
			if z == nil {
				runtime.Gosched()
				continue
			}
			p, err := f.pointByMany(z)
			if err != nil {
				report(err)
				return
			}

			// The second point is given back, and then every third one.
			if (stored+back)%3 == 1 {
				f.sets.GiveBack(z)
				back++
				continue
			}
			if err := p.commit(); err != nil {
				report(err)
				return
			}
			stored++
			if back > 0 {
				enough.Store(true)
			}
		}
	}()
	writers.Wait()
	close(done)
	others.Wait()
	select {
	case err := <-wrong:
		t.Fatalf("%v", err)
	default:
	}
	t.Logf("%d points were stored and %d given back", stored, back)
	if stored == 0 || back == 0 || !enough.Load() {
		t.Errorf("beside at most %d steps of each writer, %d points were stored and %d given back, want one given back and a later one stored, "+
			"or the test shows too little (ADR 0068 §14)", limit, stored, back)
	}

	// The points of what is left. After each of them the sealed set is gone, so two are enough.
	for range 2 {
		if z := f.sets.Seal(); z != nil {
			p, err := f.pointByMany(z)
			if err == nil {
				err = p.commit()
			}
			if err != nil {
				t.Fatalf("a point after all steps: %v", err)
			}
		}
	}
	if err := drain(f.sets); err != nil {
		t.Fatalf("%v", err)
	}
	root := f.sets.ViewObject(dirA).Root
	for what, sets := range map[string]*change.Sets{"the Sets": f.sets, "new Sets on the stored root": f.newSets(root, 1000, nil)} {
		l, err := f.wholeNames(sets, pairs)
		if err != nil {
			t.Fatalf("after all steps, %s: %v", what, err)
		}
		for i, w := range pairs {
			if _, isThere := l.cookies[w.names[acked[i]%2]]; !isThere {
				t.Errorf("after all steps, %s have not the name that step %d of writer %d made (ADR 0068 §1)", what, acked[i], i)
			}
		}
	}
	if live, sealed := f.charge(); live != 0 || sealed != 0 {
		t.Errorf("after all points and the letting go, the sets are charged %d and %d, want 0 and 0 (ADR 0068 §8)", live, sealed)
	}
	if err := f.store.intact(); err != nil {
		t.Error(err)
	}
}

// TestLetGoIsShort covers ADR 0068 §13: one hold of LetGo has a bound by bytes. It ends with the call of
// Missing that brings it to 512 KiB, and such a call has 8 names. The names are in leaves of some 50 KiB,
// so two calls can come, with 16 leaves together.
func TestLetGoIsShort(t *testing.T) {
	var calls atomic.Int64
	f := newFilesystem(t, slot, nil)
	f.letsGoFirst, f.quiet, f.hasher = true, true, countingHasher{&calls}
	f.stockDirs("", map[inode.Number][]string{dirA: nil})
	for some := range slices.Chunk(longNames(dir.Whole(), 12_000), 1000) {
		f.do(f.linkAll(dirA, some)...)
	}
	p := f.seal()
	f.do(f.intoEach(dirA, f.newLeaves(dirA))...)
	p.make()
	p.bareEnd()
	most := int64(0)
	for _, i := range f.leavesOf(dirA) {
		most = max(most, 16*int64(i.Sum.Count))
	}
	parts := 0
	for more := true; more; {
		if parts > 10_000 {
			f.fatal("LetGo still says that there is more after 10,000 parts (ADR 0068 §3)")
		}
		before := calls.Load()
		if more = f.letGo(); more {
			parts++
		}
		if n := calls.Load() - before; n > most {
			f.fatal("one LetGo asks for the hashes of %d names, want at most %d, those of 16 of the largest leaves (ADR 0068 §13)", n, most)
		}
	}
	if parts < 3 {
		f.fatal("LetGo says %d times that there is more, want at least 3 for 12,000 names (ADR 0068 §13)", parts)
	}
	f.settle()
}
