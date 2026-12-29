package inspect

// StepRecords and StepNames: the records, the names, and the counts that they give.
//
// Spec: docs/adr/0070-strata-only-mounts-and-strata-admin-describes-and-checks-a-filesystem.md §5, §8

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strings"
	"sync"

	"strata/internal/block"
	"strata/internal/dir"
	"strata/internal/inode"
	"strata/internal/seal"
	"strata/internal/tree"
	"strata/internal/vfs"
)

// blockBytes is the length of a block of the inode file.
const blockBytes = inode.PerBlock * inode.Size

// maxLost bounds what is remembered of blocks that StepRecords did not read.
const maxLost = 1 << 16

// eachBlock walks the inode file and has the crew do each block of it. It is for the lead of c.
func (r *run) eachBlock(c *crew, do func(ctx context.Context, index uint64, records []byte) error) error {
	return r.inodes.Walk(c.ctx, r.fs.state.Active.Tree, 0, func(it tree.Item) (bool, error) {
		switch {
		case it.Err != nil:
			return false, r.recordsLost(it)
		case it.Node:
			return true, nil
		case it.Off%blockBytes != 0 || it.Span%blockBytes != 0:
			// The decoder accepts a hole of any length above a block. A mount reads a record
			// by its offset, so after such a hole the leaves are not the blocks of their
			// numbers, and what is judged here would not be what a mount reads.
			it.Err = &tree.MalformedError{Ref: it.Ref, Rule: tree.RuleSpan}
			return false, r.recordsLost(it)
		case it.Ref == (block.Ref{}):
			return false, nil
		}
		return false, c.give(func(ctx context.Context) error {
			plaintext, err := r.blocks.Fetch(ctx, it.Ref)
			if err == nil && uint64(len(plaintext)) != it.Span {
				err = &tree.MalformedError{Ref: it.Ref, Rule: tree.RuleLeaf}
			}
			if err != nil {
				if !isOfBlock(err) {
					return err
				}
				it.Err = err
				return r.recordsLost(it)
			}
			return do(ctx, it.Off/blockBytes, plaintext)
		})
	})
}

func (r *run) recordsLost(it tree.Item) error {
	if !isRootUsed(it.Err) {
		// Outward, since a part of a block is lost with it.
		r.lost.add(it.Off/blockBytes, (it.Off+it.Span+blockBytes-1)/blockBytes)
	}
	return r.fault(treePlace(0, it), it.Err)
}

// eachRecord judges the records of one block, and calls visit for each that is in use. For
// one that is damaged or newer, record is nil. It reports a record only in the first step
// that could read the block.
func (r *run) eachRecord(index uint64, records []byte, visit func(n inode.Number, record *inode.Record) error) error {
	isNew := r.lost.isNew(index)
	used := uint64(0)
	for slot := range len(records) / inode.Size {
		n := inode.Number(index*inode.PerBlock + uint64(slot))
		state, record, err := r.fs.codec.Judge(n, (*inode.Raw)(records[slot*inode.Size:]))
		switch state {
		case inode.StateFree:
			continue
		case inode.StateUsed:
			used++
			if err := visit(n, &record); err != nil {
				return err
			}
			continue
		case inode.StateDamaged, inode.StateNewer:
		default:
			return err
		}
		r.metadataLost()
		kind := KindRecord
		if errors.Is(err, seal.ErrNewer) {
			kind = KindNewer
		}
		// If not every lost block is known, this can be the first look at the record. A second
		// line for it is better than none.
		if isNew || r.lost.isCut && r.lines.isNew(recordPlace(n), kind.isDamage()) {
			if err := r.emit(Finding{Kind: kind, Epoch: r.fs.state.Epoch, Inode: n, Err: err}); err != nil {
				return err
			}
		}
		if err := visit(n, nil); err != nil {
			return err
		}
	}
	if isNew {
		r.out.Lock()
		r.result.Objects += used
		r.out.Unlock()
	}
	return nil
}

// lostBlocks are the blocks of the inode file that StepRecords did not read. An entry that
// names a record of one is not at fault for that, and a later step that can read one is the
// first to judge its records.
type lostBlocks struct {
	isOpen bool // StepRecords runs

	mu     sync.Mutex
	ranges []blockRange        // ascending and apart once StepRecords has ended
	isCut  bool                // there are more
	late   map[uint64]struct{} // judged by a later step
}

// blockRange ends before end.
type blockRange struct{ first, end uint64 }

func (l *lostBlocks) add(first, end uint64) {
	l.mu.Lock()
	defer l.mu.Unlock()
	switch {
	case !l.isOpen:
		// Its records are known, or its range is.
	case len(l.ranges) == maxLost:
		l.isCut = true
	default:
		l.ranges = append(l.ranges, blockRange{first, end})
	}
}

// close is for the end of StepRecords, when no worker runs.
func (l *lostBlocks) close() {
	l.isOpen = false
	slices.SortFunc(l.ranges, func(a, b blockRange) int { return cmp.Compare(a.first, b.first) })
	// Two ranges that were rounded can share a block, and holds looks at one range only.
	merged := l.ranges[:0]
	for _, next := range l.ranges {
		if last := len(merged) - 1; last >= 0 && next.first <= merged[last].end {
			merged[last].end = max(merged[last].end, next.end)
			continue
		}
		merged = append(merged, next)
	}
	l.ranges = merged
}

// holds needs no lock: ranges does not change after close.
func (l *lostBlocks) holds(index uint64) bool {
	i, isFirst := slices.BinarySearchFunc(l.ranges, index, func(r blockRange, index uint64) int {
		return cmp.Compare(r.first, index)
	})
	return isFirst || i > 0 && index < l.ranges[i-1].end
}

// canHold is holds, and true if that is not known.
func (l *lostBlocks) canHold(index uint64) bool {
	return l.isCut || l.holds(index)
}

// isNew reports whether no step has judged the records of the block before.
func (l *lostBlocks) isNew(index uint64) bool {
	if l.isOpen {
		return true
	}
	if !l.holds(index) {
		return false
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if _, ok := l.late[index]; ok {
		return false
	}
	if l.late == nil {
		l.late = make(map[uint64]struct{})
	}
	// Above the bound a record can be reported twice. Hiding it would be worse.
	if len(l.late) < maxLost {
		l.late[index] = struct{}{}
	}
	return true
}

// readRecords is StepRecords.
func (r *run) readRecords() error {
	r.table = newTable(r.o.MaxTable)
	r.lost.isOpen = true
	m := r.begin(StepRecords, 1, r.fs.state.Active.Inodes)
	c := r.newCrew(r.ctx)
	err := c.run(func() error {
		return r.eachBlock(c, func(_ context.Context, index uint64, records []byte) error {
			p := new(piece)
			var objects, bytes, chunks uint64
			err := r.eachRecord(index, records, func(n inode.Number, record *inode.Record) error {
				_, slot := split(n)
				if record == nil {
					p.records[slot] = recordBad
					return nil
				}
				p.add(slot, record)
				objects++
				bytes = addCapped(bytes, record.Used())
				if record.Type != vfs.TypeDir {
					chunks = addCapped(chunks, mostChunks(record.Tree))
				}
				return nil
			})
			if err != nil {
				return err
			}
			r.table.addTotals(objects, bytes, chunks)
			r.table.put(index, p)
			m.advance(objects)
			return nil
		})
	})
	r.lost.close()
	return r.endStep(err)
}

// mostChunks is how many chunks a tree with this root can name. Every entry but the last of
// a file spans at least tree.MinSpan, and the spans sum to the size. The used of the root is
// no bound: only the walk of the tree finds out that it is false.
func mostChunks(root tree.Root) uint64 {
	if root.Depth == 0 {
		return 1
	}
	return root.Size/tree.MinSpan + 1
}

// readNames is StepNames, and then the counts.
func (r *run) readNames() error {
	m := r.begin(StepNames, 1, r.fs.state.Active.Inodes)
	err := r.eachDirectory(m, func(inode.Number) bool { return true }, func(n inode.Number, entries []dir.Entry) error {
		return r.reportEntries(r.table.name(n, entries, r.lost.canHold))
	})
	err = r.endStep(err)
	// The names that waited are at fault, whatever ended the step. After an end by ctx or by
	// report, emit reports nothing more.
	odd := r.reportEntries(r.table.oddFaults())
	if err != nil {
		return err
	}
	if odd != nil {
		return odd
	}
	if r.table.isFull {
		return r.emit(Finding{Kind: KindUnchecked, Epoch: r.fs.state.Epoch, Err: errTableFull})
	}
	if r.isUncounted.Load() {
		return nil
	}
	return r.count()
}

// eachDirectory walks the inode file, and each directory that isWanted accepts. do gets the
// entries of one leaf after another, and those of several directories at once.
func (r *run) eachDirectory(m *meter, isWanted func(inode.Number) bool, do func(n inode.Number, entries []dir.Entry) error) error {
	c := r.newCrew(r.ctx)
	return c.run(func() error {
		return r.eachBlock(c, func(_ context.Context, index uint64, records []byte) error {
			return r.eachRecord(index, records, func(n inode.Number, record *inode.Record) error {
				if record == nil || record.Type != vfs.TypeDir || record.Dir.Size == 0 || !isWanted(n) {
					return nil
				}
				root := record.Dir
				return c.share(func(ctx context.Context) error {
					return r.readDirectory(ctx, n, root, m, do)
				})
			})
		})
	})
}

func (r *run) readDirectory(ctx context.Context, n inode.Number, root dir.Root, m *meter, do func(inode.Number, []dir.Entry) error) error {
	return r.dirs.Walk(ctx, root, func(it dir.Item) (bool, error) {
		if it.Err != nil {
			return false, r.fault(dirPlace(n, it), it.Err)
		}
		if len(it.Entries) > 0 {
			if err := do(n, it.Entries); err != nil {
				return false, err
			}
			m.advance(uint64(len(it.Entries)))
		}
		return true, nil
	})
}

func (r *run) reportEntries(faults []entryFault) error {
	for _, f := range faults {
		if err := r.emit(Finding{
			Kind:      KindEntry,
			Epoch:     r.fs.state.Epoch,
			Inode:     f.number,
			Directory: f.directory,
			Name:      strings.Clone(f.name),
			Reason:    f.reason,
		}); err != nil {
			return err
		}
	}
	return nil
}

// count compares the names that were found with the records. No worker runs, and every
// record and every name was read.
func (r *run) count() error {
	t, epoch := r.table, r.fs.state.Epoch
	t.findLoops()
	unreached := uint64(0)
	for _, index := range t.indexes() {
		p := t.pieces[index]
		for slot := range p.records {
			what := p.records[slot] & recordMask
			if what == recordFree {
				continue
			}
			n := inode.Number(index*inode.PerBlock + uint64(slot))
			isNamed := hasName(what)
			var want, got uint64
			if d := p.dir(uint8(slot)); d != nil {
				want, got = uint64(d.nlink), 2+uint64(d.subs)
				if isNamed && d.marks&dirToRoot == 0 {
					if err := r.emit(Finding{Kind: KindLoop, Epoch: epoch, Inode: n}); err != nil {
						return err
					}
				}
				isNamed = isNamed || n == inode.Root || d.marks&dirOddName != 0
			} else {
				want, got = p.links(uint8(slot))
			}
			switch {
			case !isNamed:
				unreached++
			case want != got:
				if err := r.emit(Finding{Kind: KindLinks, Epoch: epoch, Inode: n, Want: want, Got: got}); err != nil {
					return err
				}
			}
		}
	}

	active := r.fs.state.Active
	if active.Inodes != t.objects || active.Bytes != t.bytes {
		totals := [2][2]uint64{{active.Inodes, active.Bytes}, {t.objects, t.bytes}}
		if err := r.emit(Finding{Kind: KindTotals, Epoch: epoch, Totals: totals}); err != nil {
			return err
		}
	}
	r.out.Lock()
	defer r.out.Unlock()
	r.result.Unreached = unreached
	r.result.IsCounted = true
	return nil
}
