package inode

// How changed records become a change of the inode file. The old blocks are read
// first, because a chunk is a whole block, and because the totals follow from the
// old records and the new ones.
//
// One block that cannot be read must not stop the others from being saved. So
// Edit finds out which blocks those are, and the caller leaves them out.
//
// Spec: docs/adr/0065-a-handle-is-a-number-and-a-random-generation-and-a-new-inode-goes-near-its-directory.md §12

import (
	"context"
	"errors"
	"fmt"
	"math"
	"math/bits"
	"sync"

	"strata/internal/block"
	"strata/internal/seal"
	"strata/internal/tree"
)

const (
	// readRun is how many blocks the second pass reads at once.
	readRun = 8

	// maxStoreFailures is the number of objects with a store failure at which Edit
	// tries no more. A store that does not answer takes minutes for each.
	maxStoreFailures = 5
)

// BlocksError says which blocks Edit did not get, in ascending order. Each could
// not be read, or was not tried because Edit stopped early. The first was always
// tried. Err is its error, and Unwrap returns it.
type BlocksError struct {
	Blocks []uint64
	Err    error
}

// Error holds the number of blocks, the first of them and the text of Err.
func (e *BlocksError) Error() string {
	if len(e.Blocks) == 0 {
		return fmt.Sprintf("blocks of the inode file were not read: %v", e.Err)
	}
	return fmt.Sprintf("blocks of the inode file were not read: %d, the first is block %d: %v",
		len(e.Blocks), e.Blocks[0], e.Err)
}

// Unwrap returns Err.
func (e *BlocksError) Unwrap() error {
	return e.Err
}

// Changed is the new content of one record. A zero Raw makes the record free.
type Changed struct {
	Number Number
	Raw    Raw
}

// Edit turns changed records into a change of the file for tree.Splice, and
// returns the new totals. The new FileRecord has them, and the Root that Splice
// returns. After an error every result is zero. Edit changes and keeps none of its
// arguments.
//
// It returns ErrInvalid before any fetch if at is not one for Read, if changed does
// not ascend strictly or has a number that no object has, if a new Raw is damaged
// or newer, if record 1 becomes free, and if record 1 is not in changed for the zero
// FileRecord. It does not judge the step from the old record to the new one, which
// can be the sum of several.
//
// It returns a *BlocksError if it did not get every old block. Else it returns the
// error of the lowest number in changed whose stored record is damaged or newer: a
// *RecordError or a *VersionError. A record that is not in changed keeps its bytes,
// also if it is damaged or newer. The end of ctx and block.ErrClosed end the call at
// once, and that error is returned unchanged.
func (f *File) Edit(ctx context.Context, at FileRecord, changed []Changed) (e tree.Edit, inodes, bytes uint64, err error) {
	if !at.isValid() {
		return tree.Edit{}, 0, 0, ErrInvalid
	}
	oldSize := at.Tree.Size
	after, newSize, err := f.judgeChanged(oldSize, changed)
	if err != nil {
		return tree.Edit{}, 0, 0, err
	}

	edited := groupByBlock(changed, oldSize)
	// The blocks ascend, so the ones to read are the first.
	olds := edited
	for len(olds) > 0 && olds[len(olds)-1].index*blockSize >= oldSize {
		olds = olds[:len(olds)-1]
	}
	if err := f.readOld(ctx, at.Tree, olds); err != nil {
		return tree.Edit{}, 0, 0, err
	}

	var before tally
	var chunks []tree.Chunk
	for _, b := range edited {
		isChanged, err := f.apply(b, &before)
		if err != nil {
			return tree.Edit{}, 0, 0, err
		}
		if isChanged {
			chunks = append(chunks, tree.Chunk{Index: b.index, Data: b.data})
		}
	}

	// The old totals can be wrong, and that must not fail the point. So only the
	// result is put in its range (ADR 0065 §3).
	after.inodes.add(at.Inodes)
	after.bytes.add(at.Bytes)
	inodes = after.inodes.less(before.inodes, 1, maxInodes(newSize))
	bytes = after.bytes.less(before.bytes, 0, math.MaxInt64)
	return tree.Edit{Keep: oldSize, Size: newSize, Chunks: chunks}, inodes, bytes, nil
}

// judgeChanged checks changed, and returns what its records add to the totals and
// the new size of the file.
func (f *File) judgeChanged(oldSize uint64, changed []Changed) (tally, uint64, error) {
	if oldSize == 0 && (len(changed) == 0 || changed[0].Number != Root) {
		return tally{}, 0, ErrInvalid
	}
	var after tally
	newSize := oldSize
	last := Number(0)
	for i := range changed {
		c := &changed[i]
		// Since last begins at 0, this refuses number 0 too.
		if c.Number <= last || c.Number > MaxNumber {
			return tally{}, 0, ErrInvalid
		}
		last = c.Number
		state, r, err := f.codec.Judge(c.Number, &c.Raw)
		if err != nil || state == StateFree && c.Number == Root {
			return tally{}, 0, ErrInvalid
		}
		if state == StateUsed {
			after.add(&r)
			newSize = max(newSize, (blockOf(c.Number)+1)*blockSize)
		}
	}
	return after, newSize, nil
}

// blockOf is the index of the block that has record n.
func blockOf(n Number) uint64 {
	return uint64(n) / PerBlock
}

// blockEdit is one block with changed records.
type blockEdit struct {
	index   uint64
	changed []Changed // a part of the argument of Edit, which is not written to
	data    []byte    // the whole block, in memory of its own: it can become a chunk
}

// groupByBlock returns the blocks that have a number of changed, in ascending
// order, with zeros for data. A block past the old end that gets only free records
// is left out. It can also lie past the new end, where no chunk may be.
func groupByBlock(changed []Changed, oldSize uint64) []*blockEdit {
	var edited []*blockEdit
	for len(changed) > 0 {
		index := blockOf(changed[0].Number)
		n := 0
		isUsed := false
		for n < len(changed) && blockOf(changed[n].Number) == index {
			isUsed = isUsed || changed[n].Raw != (Raw{})
			n++
		}
		if isUsed || index*blockSize < oldSize {
			edited = append(edited, &blockEdit{
				index:   index,
				changed: changed[:n],
				data:    make([]byte, blockSize),
			})
		}
		changed = changed[n:]
	}
	return edited
}

// apply puts the changed records into the data of b, and adds the records that they
// replace to before. It reports whether a byte changed. The error is that of Judge
// for the first record that is damaged or newer.
func (f *File) apply(b *blockEdit, before *tally) (bool, error) {
	isChanged := false
	for i := range b.changed {
		c := &b.changed[i]
		at := uint64(c.Number) % PerBlock * Size
		stored := (*Raw)(b.data[at : at+Size])
		state, r, err := f.codec.Judge(c.Number, stored)
		if err != nil {
			return false, err
		}
		if state == StateUsed {
			before.add(&r)
		}
		if *stored != c.Raw {
			*stored = c.Raw
			isChanged = true
		}
	}
	return isChanged, nil
}

// tally is what records add to the two totals of the file.
type tally struct {
	inodes, bytes wideSum
}

func (t *tally) add(r *Record) {
	t.inodes.add(1)
	t.bytes.add(r.Used())
}

// wideSum is a sum in 128 bits. One used can be 2^62, so a few hostile records are
// enough to wrap a sum in 64 bits.
type wideSum struct {
	hi, lo uint64
}

func (s *wideSum) add(n uint64) {
	var carry uint64
	s.lo, carry = bits.Add64(s.lo, n, 0)
	s.hi += carry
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

// readOld fills the data of the blocks from the old file. Its error is a
// *BlocksError, or one that ends Edit at once.
//
// One read for all blocks is the fastest, but its first failure stops it. So after
// a failure a second pass finds the blocks that cannot be read. It reads runs, so
// that one bad block does not make every other one wait for its turn (ADR 0065
// §12, "How Edit reads the old blocks").
func (f *File) readOld(ctx context.Context, root tree.Root, olds []*blockEdit) error {
	if len(olds) == 0 {
		return nil
	}
	err := readInto(ctx, f.trees, root, olds)
	if err == nil {
		return nil
	}
	if endsEdit(err) {
		return err
	}

	// The failure of the first pass is not remembered: each object gets a second
	// chance.
	trees, err := tree.New(&failedOnce{Blocks: f.blocks, failed: make(map[block.Ref]error)}, tree.InodeFileLayout())
	if err != nil {
		return err
	}
	var missed BlocksError
	storeFailures := make(map[block.Ref]struct{})
	for start := 0; start < len(olds); start += readRun {
		run := olds[start:min(start+readRun, len(olds))]
		err := readInto(ctx, trees, root, run)
		if err == nil {
			continue
		}
		if endsEdit(err) {
			return err
		}
		for i := range run {
			// A run of one block was read alone already.
			if len(run) > 1 {
				err = readInto(ctx, trees, root, run[i:i+1])
			}
			if err == nil {
				continue
			}
			if endsEdit(err) {
				return err
			}
			missed.add(run[i], err)
			if ref, ok := storeFailure(err); ok {
				storeFailures[ref] = struct{}{}
			}
			if len(storeFailures) == maxStoreFailures {
				for _, b := range olds[start+i+1:] {
					missed.add(b, err)
				}
				return &missed
			}
		}
	}
	if len(missed.Blocks) > 0 {
		return &missed
	}
	return nil
}

// add adds a block after those that e has. Only the error of the first is kept.
func (e *BlocksError) add(b *blockEdit, err error) {
	if len(e.Blocks) == 0 {
		e.Err = err
	}
	e.Blocks = append(e.Blocks, b.index)
}

// readInto reads the blocks in one call. After an error their data is undefined.
func readInto(ctx context.Context, trees *tree.Trees, root tree.Root, blocks []*blockEdit) error {
	parts := make([]tree.Part, len(blocks))
	for i, b := range blocks {
		parts[i] = tree.Part{Off: b.index * blockSize, P: b.data}
	}
	return trees.ReadAt(ctx, root, parts)
}

// endsEdit reports whether an error of a read is about no block, so that nothing
// more can be read: ctx has ended, or the block layer is closed.
//
// The type decides, as in ADR 0064 §11. A timeout of the store matches
// context.DeadlineExceeded too, while ctx is alive.
func endsEdit(err error) bool {
	switch e := err.(type) {
	case *block.Error:
		return errors.Is(e, block.ErrClosed)
	case *tree.MalformedError:
		return false
	}
	return true
}

// storeFailure returns the object of an error that says nothing about the block,
// and false for one that does (ADR 0065 §12, "The early stop"). A body in a form that
// this release does not know is about the block too. err is not one that ends Edit.
func storeFailure(err error) (block.Ref, bool) {
	e, ok := err.(*block.Error)
	if !ok || errors.Is(e, block.ErrMissing) || errors.Is(e, block.ErrDamaged) ||
		errors.Is(e, tree.ErrMalformed) || errors.Is(e, seal.ErrNewer) {
		return block.Ref{}, false
	}
	return e.Ref, true
}

// failedOnce is the tree.Blocks of one second pass. It does not ask again for an
// object that failed in this pass: a bad node fails up to 1,638 blocks, and each of
// them would wait for it.
type failedOnce struct {
	tree.Blocks

	// mu guards failed, which only grows. It is never held during a fetch.
	mu     sync.Mutex
	failed map[block.Ref]error
}

// Fetch replaces that of the Blocks inside.
func (f *failedOnce) Fetch(ctx context.Context, r block.Ref) ([]byte, error) {
	if err := f.failure(r); err != nil {
		return nil, err
	}
	plaintext, err := f.Blocks.Fetch(ctx, r)
	// The end of ctx is no *block.Error, and says nothing about the object. In a run
	// it can come from the failure of another block.
	if e, ok := err.(*block.Error); ok {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.failed[r] = e
	}
	return plaintext, err
}

// failure returns how r failed in this pass, or nil.
func (f *failedOnce) failure(r block.Ref) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.failed[r]
}
