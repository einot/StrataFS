package change

// The totals of the filesystem: those of the stored root, and what the steps of both
// sets add to them. Each step adds its part once, so nobody has to look at every change.
//
// Spec: docs/adr/0069-the-new-backend-answers-each-call-from-one-view-and-a-read-waits-while-the-store-is-away.md §9

import (
	"math"
	"math/bits"

	"strata/internal/dir"
)

// Totals is what FSSTAT shows of the filesystem now.
type Totals struct {
	Inodes uint64 // the objects, the root directory included. Exact
	Bytes  uint64 // the sum of Used of all objects. An estimate until both sets are empty
}

// Totals is one shared hold of the gate, and takes the same time whatever the sets have.
func (s *Sets) Totals() Totals {
	s.gate.RLock()
	defer s.gate.RUnlock()
	all := s.live.tally
	if s.sealed != nil {
		all.join(&s.sealed.set.tally)
	}

	// The root and the stored records can claim anything, so only the results are put in
	// a range, and nothing before them can wrap.
	var more, less wideSum
	more.add(s.root.Inodes)
	if all.objects >= 0 {
		more.add(uint64(all.objects))
	} else {
		less.add(uint64(-all.objects))
	}
	all.added.add(s.root.Bytes)
	return Totals{
		Inodes: more.less(less, 0, math.MaxUint64),
		Bytes:  all.added.less(all.taken, 0, math.MaxInt64),
	}
}

// tally is what the steps of one set add to the totals. The bytes are two sums, since
// their difference can be out of every range until the last of them is in.
type tally struct {
	objects      int64
	added, taken wideSum // the bytes
}

// note adds the change of one object. before and after are its Used right before the
// step and right after it, and 0 where it is not there.
func (t *tally) note(o *stepObject, before, after uint64) {
	switch {
	case o.isMade && !o.isFreed:
		t.objects++
	case o.isFreed && !o.isMade:
		t.objects--
	}
	t.added.add(after)
	t.taken.add(before)
}

// join adds what the steps of another set add.
func (t *tally) join(other *tally) {
	t.objects += other.objects
	t.added.addSum(other.added)
	t.taken.addSum(other.taken)
}

// usedNow is the Used that Step.Object would give for o in a step of its own, with the
// sets as they are now. o is there, and gives only its number and its stored roots.
//
// It does not ask for the type, which a step that freed the object no longer has. A
// directory has no data, and nothing else has names, so one of the two parts is 0.
func (s *Sets) usedNow(o *stepObject) uint64 {
	used, size := o.root.Used, o.root.Size
	live, sealed := s.dataOf(o.number)
	// The live set comes last, since it has the newest size.
	for _, f := range []*file{sealed, live} {
		if f != nil {
			used += f.added
			size = f.size
		}
	}

	entries := int64(o.dir.Size)
	liveNames, sealedNames := s.namesOf(o.number)
	for _, t := range []*names{sealedNames, liveNames} {
		entries += t.sums(dir.Whole()).Bytes
	}
	return min(used, size) + uint64(max(entries, 0))
}

// wideSum is a sum in 128 bits. One Used of a stored record can be 2^62, so a few
// hostile records are enough to wrap a sum in 64 bits.
//
// It is a copy of wideSum in internal/inode/edit.go, with addSum beside it.
type wideSum struct {
	hi, lo uint64
}

func (s *wideSum) add(n uint64) {
	var carry uint64
	s.lo, carry = bits.Add64(s.lo, n, 0)
	s.hi += carry
}

// addSum adds a whole sum.
func (s *wideSum) addSum(other wideSum) {
	var carry uint64
	s.lo, carry = bits.Add64(s.lo, other.lo, 0)
	s.hi += other.hi + carry
}

// less returns s-other, or the nearest end if that is not from least to most.
func (s wideSum) less(other wideSum, least, most uint64) uint64 {
	lo, borrow := bits.Sub64(s.lo, other.lo, 0)
	hi, borrow := bits.Sub64(s.hi, other.hi, borrow)
	switch {
	case borrow != 0:
		return least
	case hi != 0:
		return most
	}
	return min(max(lo, least), most)
}
