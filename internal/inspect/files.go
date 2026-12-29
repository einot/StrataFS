package inspect

// StepFiles and StepLook: the trees of the files, and the chunks that are fetched.
//
// Spec: docs/adr/0070-strata-only-mounts-and-strata-admin-describes-and-checks-a-filesystem.md §5, §8;
// docs/adr/0064-a-file-tree-is-a-doubling-grid-so-equal-bytes-give-an-equal-tree.md §11

import (
	"context"
	"sync"
	"sync/atomic"

	"strata/internal/block"
	"strata/internal/inode"
	"strata/internal/seal"
	"strata/internal/tree"
	"strata/internal/vfs"
)

// memoBytes is about what an entry of a memo takes, with the room that its map leaves free.
const memoBytes = 128

// readFiles is StepFiles, with its passes of StepList.
func (r *run) readFiles() error {
	if !r.o.Contents {
		r.names.reset(r)
	}
	err := r.walkFiles(StepFiles)
	if err == nil && !r.o.Contents {
		err = r.compareRest()
	}
	r.suspects = r.names.takeSuspects()
	return r.endStep(err)
}

// lookAtChunks is StepLook.
func (r *run) lookAtChunks() error {
	return r.endStep(r.walkFiles(StepLook))
}

func (r *run) walkFiles(step Step) error {
	s := &fileStep{
		run:    r,
		isLook: step == StepLook,
		meter:  r.begin(step, 1, r.fs.state.Active.Bytes),
		crew:   r.newCrew(r.ctx),
		trees:  newMemo[treeKey, uint64](r.o.Memory / 16),
		sound:  newMemo[seal.Name, uint64](r.o.Memory / 8),
	}
	return s.crew.run(func() error { return r.eachBlock(s.crew, s.block) })
}

// fileStep is one walk of all files.
type fileStep struct {
	run    *run
	isLook bool // fetch the chunks that are suspects, and nothing else
	meter  *meter
	crew   *crew

	// trees are the trees that need no second walk, with the number of their chunks: every
	// block of them was sound, and in StepLook none is a suspect.
	trees *memo[treeKey, uint64]
	sound *memo[seal.Name, uint64] // the lengths of chunks that were fetched and are sound
}

// treeKey is a whole tree.Root with a Depth above 0. CheckRoot has seen that the Inline of
// such a root is zero.
type treeKey struct {
	size, used uint64
	depth      uint32
	name       seal.Name
}

func (s *fileStep) block(ctx context.Context, index uint64, records []byte) error {
	// What has no chunk is counted too, since the total has it.
	other := uint64(0)
	err := s.run.eachRecord(index, records, func(n inode.Number, record *inode.Record) error {
		if record == nil {
			return nil
		}
		if record.Type == vfs.TypeDir || record.Tree.Name == (seal.Name{}) {
			other = addCapped(other, record.Used())
			return nil
		}
		root := record.Tree
		if root.Depth == 0 {
			return s.file(ctx, n, root)
		}
		return s.crew.share(func(ctx context.Context) error { return s.file(ctx, n, root) })
	})
	s.meter.advance(other)
	return err
}

// file walks the tree of one file or symlink.
func (s *fileStep) file(ctx context.Context, n inode.Number, root tree.Root) error {
	key := treeKey{size: root.Size, used: root.Used, depth: root.Depth, name: root.Name}
	if root.Depth > 0 {
		if chunks, ok := s.trees.get(key); ok {
			s.count(chunks)
			s.meter.advance(root.Used)
			return nil
		}
	}
	f := &fileWalk{step: s, inode: n, key: key}
	f.open.Store(1)
	err := s.run.trees.Walk(ctx, root, 0, func(it tree.Item) (bool, error) { return f.item(ctx, it) })
	if err == nil {
		err = f.flush(ctx)
	}
	if err != nil {
		return err
	}
	f.done()
	return nil
}

// count adds places that name a chunk. StepLook sees the same ones again.
func (s *fileStep) count(chunks uint64) {
	if !s.isLook {
		s.run.chunks.Add(chunks)
	}
}

// fileWalk is the walk of one tree.
type fileWalk struct {
	step  *fileStep
	inode inode.Number
	key   treeKey

	chunks uint64   // so far
	names  []uint64 // of the last node, for StepList
	read   uint64   // bytes that the last node names, and that were not fetched

	open  atomic.Int64 // the walk, and its chunks that are not judged yet
	isBad atomic.Bool  // the tree must be walked again for the next file that has it
}

func (f *fileWalk) item(ctx context.Context, it tree.Item) (bool, error) {
	s := f.step
	switch {
	case it.Err != nil:
		f.isBad.Store(true)
		if !isRootUsed(it.Err) {
			f.read = addCapped(f.read, it.Child.Used) // of no use to wait for
		}
		return false, s.run.fault(treePlace(f.inode, it), it.Err)
	case it.Node:
		return true, f.flush(ctx)
	case it.Ref == (block.Ref{}):
		return false, nil
	}

	f.chunks++
	s.count(1)
	first := firstBytes(it.Ref.Name)
	switch {
	case s.isLook && !s.run.isSuspect(first):
		f.read += it.Span
		return false, nil
	case s.isLook:
		f.isBad.Store(true) // each file that names a suspect gets its line
	case !s.run.o.Contents:
		f.names = append(f.names, first)
		f.read += it.Span
		return false, nil
	}
	f.open.Add(1)
	return false, s.crew.share(func(ctx context.Context) error {
		if err := f.fetch(ctx, it); err != nil {
			return err
		}
		f.done()
		return nil
	})
}

// flush is for the end of each node that names chunks.
func (f *fileWalk) flush(ctx context.Context) error {
	if len(f.names) > 0 {
		if err := f.step.run.collect(ctx, f.names); err != nil {
			return err
		}
		f.names = f.names[:0]
	}
	f.step.meter.advance(f.read)
	f.read = 0
	return nil
}

// fetch looks at one chunk. Its length is compared at each place: a chunk that is sound can
// still be the wrong one for a place (ADR 0064 §11).
func (f *fileWalk) fetch(ctx context.Context, it tree.Item) error {
	s := f.step
	length, ok := s.sound.get(it.Ref.Name)
	if !ok {
		plaintext, err := s.run.blocks.Fetch(ctx, it.Ref)
		if err != nil {
			if !isOfBlock(err) {
				return err
			}
			f.isBad.Store(true)
			if err := s.run.fault(treePlace(f.inode, it), err); err != nil {
				return err
			}
			s.meter.advance(it.Span)
			return nil
		}
		length = uint64(len(plaintext))
		s.sound.put(it.Ref.Name, length)
	}
	if length != it.Span {
		f.isBad.Store(true)
		err := &tree.MalformedError{Ref: it.Ref, Rule: tree.RuleLeaf}
		if err := s.run.fault(treePlace(f.inode, it), err); err != nil {
			return err
		}
	}
	s.meter.advance(it.Span)
	return nil
}

// done ends the walk or one chunk. The last one knows whether the whole tree is sound.
func (f *fileWalk) done() {
	if f.open.Add(-1) == 0 && !f.isBad.Load() && f.key.depth > 0 {
		f.step.trees.put(f.key, f.chunks)
	}
}

// memo is a map with a bound. When it is full, a new entry takes the place of any other.
type memo[K comparable, V any] struct {
	most int

	mu   sync.Mutex
	held map[K]V
}

func newMemo[K comparable, V any](bytes int64) *memo[K, V] {
	return &memo[K, V]{most: int(bytes / memoBytes), held: make(map[K]V)}
}

func (m *memo[K, V]) get(key K) (V, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	v, ok := m.held[key]
	return v, ok
}

func (m *memo[K, V]) put(key K, v V) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.held[key]; !ok && len(m.held) >= m.most {
		for other := range m.held {
			delete(m.held, other)
			break
		}
	}
	m.held[key] = v
}
