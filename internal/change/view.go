package change

import (
	"bytes"
	"cmp"
	"math"
	"slices"

	"strata/internal/dir"
	"strata/internal/inode"
	"strata/internal/tree"
)

// ObjectView is what the sets have of an object at one moment. A reader looks at IsGone
// first: then only Root and IsNew say something.
type ObjectView struct {
	Root      inode.FileRecord // the stored root of this moment
	IsNew     bool             // the object is not in Root
	IsGone    bool             // the sets removed it
	HasRecord bool             // a set has its attributes
	Record    inode.Record     // Tree and Dir are zero
	HasSize   bool             // a set has the size of the file
	Size      uint64
	Added     uint64 // the bytes of the changed chunks of a file, for Used
	Bytes     int64  // what the sets add to the bytes and to the names of a directory
	Count     int64
}

// FileView is the bytes of one range. What no Part has comes from the tree in Root below Keep, and is
// zero from Keep on.
type FileView struct {
	ObjectView
	Keep  uint64
	Parts []tree.Part // ascending. Nobody may change P
}

// ViewObject is one shared hold of the gate, and fetches nothing.
func (s *Sets) ViewObject(n inode.Number) ObjectView {
	s.gate.RLock()
	defer s.gate.RUnlock()
	return s.viewObject(n)
}

// viewObjects is viewObject of each of numbers, in their order.
func (s *Sets) viewObjects(numbers []inode.Number) []ObjectView {
	views := make([]ObjectView, len(numbers))
	for i, n := range numbers {
		views[i] = s.viewObject(n)
	}
	return views
}

// viewObject is ViewObject for a holder of the gate.
func (s *Sets) viewObject(n inode.Number) ObjectView {
	v := ObjectView{Root: s.root}
	live, sealed := s.entriesOf(n)
	// The live set comes last, since it has the newest state.
	for _, o := range []*object{sealed, live} {
		if o == nil {
			continue
		}
		v.IsNew, v.IsGone = v.IsNew || o.isNew, o.isFree
		if o.hasRecord {
			v.HasRecord, v.Record = true, o.record
		}
	}
	if v.IsGone {
		v.HasRecord, v.Record = false, inode.Record{}
		return v
	}
	liveData, sealedData := s.dataOf(n)
	for _, f := range []*file{sealedData, liveData} {
		if f != nil {
			v.HasSize = true
			v.Size = f.size
			v.Added += f.added
		}
	}
	liveNames, sealedNames := s.namesOf(n)
	for _, t := range []*names{sealedNames, liveNames} {
		sums := t.sums(dir.Whole())
		v.Bytes += sums.Bytes
		v.Count += sums.Count
	}
	return v
}

// ViewFile is ViewObject with the changed bytes from off to end. If no set has the
// size of the file, Keep is math.MaxUint64 and there are no Parts.
//
// TLA+: docs/tla/TreeData.tla TakeView
func (s *Sets) ViewFile(n inode.Number, off, end uint64) FileView {
	s.gate.RLock()
	defer s.gate.RUnlock()
	v := FileView{ObjectView: s.viewObject(n), Keep: math.MaxUint64}
	if !v.HasSize {
		return v
	}
	live, sealed := s.dataOf(n)
	hidden := uint64(math.MaxUint64) // where the live set hides the sealed bytes
	if live != nil {
		v.Keep, hidden = live.keep, live.keep
	}
	if sealed != nil {
		v.Keep = min(v.Keep, sealed.keep)
	}
	end = min(end, v.Size)
	if off >= end {
		return v
	}

	type found struct {
		slot  uint64
		chunk chunk
	}
	var all []found
	first, after := off/s.slot, slotCount(end, s.slot)
	if live != nil {
		for slot, c := range live.chunks.ascend(first, after) {
			all = append(all, found{slot: slot, chunk: c})
		}
	}
	if sealed != nil {
		after = max(first, min(after, slotCount(hidden, s.slot)))
		for slot, c := range sealed.chunks.ascend(first, after) {
			if live != nil {
				if _, ok := live.chunks.get(slot); ok {
					continue
				}
			}
			c.length = min(c.length, hidden-slot*s.slot)
			all = append(all, found{slot: slot, chunk: c})
		}
	}
	slices.SortFunc(all, func(a, b found) int { return cmp.Compare(a.slot, b.slot) })

	for _, f := range all {
		start := f.slot * s.slot
		from, to := max(off, start), min(end, start+f.chunk.length)
		if from >= to {
			continue
		}
		p := f.chunk.bytes()[from-start : to-start]
		// The next step can write in a buffer that was never sealed.
		if f.chunk.buf.made == s.live.number {
			p = bytes.Clone(p)
		}
		v.Parts = append(v.Parts, tree.Part{Off: from, P: p})
	}
	return v
}
