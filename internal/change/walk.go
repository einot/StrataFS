package change

// The walk upward from the target of a move, which keeps a directory out of its own
// subtree. A call can need many looks for it, and no look but the first begins at the
// target: the Need keeps the place that the walk has reached.
//
// Spec: docs/adr/0065-a-handle-is-a-number-and-a-random-generation-and-a-new-inode-goes-near-its-directory.md §9;
// docs/adr/0068-a-call-that-must-be-durable-waits-for-a-consistency-point-that-it-shares.md §3, §8, §13

import (
	"strata/internal/inode"
	"strata/internal/vfs"
)

// walkFloor is the least room for new blocks while a walk has not ended. The way to one
// ancestor has at most three blocks below the top node, and is held in that room (§8).
const walkFloor = 3 * (maxBlock + kib)

// pair is what IsBelow is asked for.
type pair struct {
	d, top inode.Number
}

// walk is a walk upward and the place that it has reached. Its size does not grow with
// the way. The zero value stands for no walk.
type walk struct {
	pair pair

	// moves is that of the Sets when the walk began. While it is the same, each directory
	// that the walk has passed has the same parent (§3).
	moves uint64

	// generation is that of the directory pair.d when the walk began, or 0 before a run had
	// its record. Another one is another directory with that number. No used record has the
	// generation 0. The place and the answer are good only while both this and moves are the
	// same: a removal and a creation change no number of moves.
	generation uint64

	at   inode.Number // the directory whose parent comes next
	from inode.Number // the one below it, which has it as its parent. At first d

	// The loop finder: marked is replaced after 1, 2, 4, 8 and so on steps, and steps
	// counts those since then. A walk that comes to marked again is in a loop.
	marked      inode.Number
	steps, most uint64

	// Exemption E27 (docs/adr/exemptions.md) covers these two.
	isEnded bool
	isBelow bool // the answer, if the walk has ended
}

func newWalk(p pair, moves, generation uint64) walk {
	return walk{pair: p, moves: moves, generation: generation, at: p.d, from: p.d, marked: p.d, most: 1}
}

// isOpen reports whether there is a walk that has not ended.
func (w *walk) isOpen() bool {
	return *w != (walk{}) && !w.isEnded
}

// goTo makes parent, which is that of at, the next directory. It is false for a loop,
// and then changes nothing.
func (w *walk) goTo(parent inode.Number) bool {
	if parent == w.marked {
		return false
	}
	w.from, w.at = w.at, parent
	w.steps++
	if w.steps == w.most {
		w.marked, w.steps, w.most = parent, 0, 2*w.most
	}
	return true
}

// IsBelow says whether directory d is top or lies below it. It walks upward from d, by the parents that
// the sets have (ADR 0065 §9), and the Need keeps its place (§3).
//
// A step asks for one pair at most: another one in the same run gives ErrInvalid. So does a number that is
// no directory in use, and a directory that the run itself created. A chain of parents that does not end
// at the root directory gives an *inode.RecordError with inode.RuleParent.
//
// Look walks as far as the blocks reach that somebody holds, and Apply not at all. The walk begins again if
// a directory has moved since, or if the number d now is another directory, with another Generation. A step
// that hides an error of IsBelow fails all the same, since it has no answer.
func (s *Step) IsBelow(d, top inode.Number) (bool, error) {
	r := s.run
	if r == nil {
		return false, ErrInvalid
	}
	isBelow, err := r.isBelow(s, pair{d: d, top: top})
	switch {
	case err == ErrAgain:
		r.lacksAnswer = true
	case err != nil && r.walkErr == nil:
		r.walkErr = err
	case err == nil && !isBelow:
		r.isNotBelow = true
	}
	return isBelow, err
}

func (r *run) isBelow(s *Step, p pair) (bool, error) {
	if !r.asksWalk {
		r.asksWalk, r.pair, r.walk = true, p, r.need.walk
	}
	if p != r.pair {
		return false, ErrInvalid
	}
	moves := r.sets.moves
	if r.walk.pair != p || r.walk.moves != moves {
		r.walk = newWalk(p, moves, 0)
	}
	// Each run looks these two up, so their blocks are blocks of the change. As blocks of
	// the walk they would go when it goes on, and the next look would lack them again.
	for _, n := range []inode.Number{p.d, p.top} {
		o, err := s.directory(n)
		if err == nil && o.isMade {
			err = ErrInvalid // the sets have no parent of it
		}
		if err != nil {
			if err == ErrInvalid {
				r.walk = walk{} // there is nothing to walk
			}
			return false, err
		}
	}
	// Another call can have removed d, and a new directory can have got its number.
	if g := r.objects[p.d].record.Generation; r.walk.generation != g {
		r.walk = newWalk(p, moves, g)
	}
	if r.walk.isEnded {
		return r.walk.isBelow, nil
	}
	if r.isLast {
		return false, ErrAgain
	}
	return r.goUp()
}

// goUp walks until the walk ends, or a block is lacked. After an error the walk stays
// where it is, so the next look finds the same.
func (r *run) goUp() (bool, error) {
	w := &r.walk
	for w.at != w.pair.top && w.at != inode.Root {
		r.unask(forWalk) // the way to the one before
		parent, isDir, err := r.parentOf(w.at)
		switch {
		case err == errLacked:
			return false, ErrAgain
		case err != nil:
			return false, err
		case !isDir:
			return false, &inode.RecordError{Number: w.from, Rule: inode.RuleParent}
		}
		if !w.goTo(parent) {
			return false, &inode.RecordError{Number: w.at, Rule: inode.RuleParent}
		}
	}
	r.unask(forWalk)
	w.isEnded, w.isBelow = true, w.at == w.pair.top
	return w.isBelow, nil
}

// parentOf returns the parent that the sets have of a directory, and false if n is no
// directory in use. When the walk runs, the step has moved nothing, so the notes of the
// run have the same parent. But the step can have freed n. A directory without notes gets
// none here. The read compares each node and the block with what is said above them, as
// soon as it has them.
func (r *run) parentOf(n inode.Number) (parent inode.Number, isDir bool, err error) {
	if o := r.objects[n]; o != nil {
		return o.record.Parent, o.isThere && o.record.Type == vfs.TypeDir, nil
	}
	live, sealed := r.sets.entriesOf(n)
	for _, e := range []*object{live, sealed} {
		switch {
		case e == nil:
		case e.isFree:
			return 0, false, nil
		case e.hasRecord:
			return e.record.Parent, e.record.Type == vfs.TypeDir, nil
		}
	}
	defer r.asks(forWalk)()
	record, isUsed, err := r.sets.readRecord(r.records, n)
	if err != nil {
		return 0, false, err
	}
	return record.Parent, isUsed && record.Type == vfs.TypeDir, nil
}

// needsFloor reports whether the charge has the floor of a walk. It is asked when the
// step has ended, before its changes are judged.
func (r *run) needsFloor() bool {
	if r.asksWalk {
		return r.lacksAnswer || r.walkErr != nil
	}
	// The step has not come to its IsBelow, as after a Drop.
	return len(r.lacked) > 0 && r.need.walk.isOpen()
}
