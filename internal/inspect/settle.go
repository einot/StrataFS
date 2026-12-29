package inspect

// What a fault is worth: a place that seems to be missing or damaged is looked at again
// before it is reported, because a mount can have changed the filesystem meanwhile.
//
// Spec: docs/adr/0070-strata-only-mounts-and-strata-admin-describes-and-checks-a-filesystem.md §5, §6

import (
	"context"
	"errors"
	"fmt"
	"sync"

	"strata/internal/block"
	"strata/internal/dir"
	"strata/internal/fsinfo"
	"strata/internal/inode"
	"strata/internal/seal"
	"strata/internal/store"
	"strata/internal/tree"
	"strata/internal/vfs"
	"strata/internal/volume"
)

const (
	maxSuspected = 1024    // places that are settled together
	maxLines     = 1 << 16 // places of metadata that are remembered

	// cookieBits is how far a hash is shifted in the cookie of an entry (ADR 0066 §1).
	cookieBits = 7
)

var (
	errSoundNow       = errors.New("this block could not be read at first, and can be read now, so what is below it was not checked; run it again")
	errGoneChanged    = errors.New("the block is gone, and the filesystem has changed here since the check began; run it again")
	errDamagedChanged = errors.New("the block is damaged, and the filesystem has changed here since the check began; run it again")
)

// The levels of what is not a node. A block of a directory has the level that its parent
// gives, and a leaf of a directory has 0.
const (
	levelLeaf   = -1 // of a file or the inode file
	levelRecord = -2 // the fault is in the record, and no block is at fault
)

// place is where a block is named.
type place struct {
	inode inode.Number // 0 for the inode file
	isDir bool
	start uint64 // an offset, or in a directory the first hash of the range
	span  uint64 // bytes; 0 in a directory
	bits  uint8  // of the range; 0 outside a directory
	level int
	ref   block.Ref
}

// recordPlace is for a fault in the record of n.
func recordPlace(n inode.Number) place {
	return place{inode: n, level: levelRecord}
}

// treePlace is the place of an item in the tree of n.
func treePlace(n inode.Number, it tree.Item) place {
	if isRootUsed(it.Err) {
		return recordPlace(n)
	}
	p := place{inode: n, start: it.Off, span: it.Span, level: levelLeaf, ref: it.Ref}
	if it.Node {
		p.level = it.Level
	}
	return p
}

// dirPlace is the place of an item in the directory n.
func dirPlace(n inode.Number, it dir.Item) place {
	if it.Ref == (block.Ref{}) {
		return recordPlace(n)
	}
	return place{inode: n, isDir: true, start: it.Range.Start, bits: it.Range.Bits, level: it.Level, ref: it.Ref}
}

func (p place) isChunk() bool { return p.ref.Kind == seal.KindData }

// isRootUsed reports whether err is the one fault of a tree that hides nothing.
func isRootUsed(err error) bool {
	malformed, ok := err.(*tree.MalformedError)
	return ok && malformed.Rule == tree.RuleRootUsed
}

// fault takes a fault of the state that Open found. One that a change of a mount can
// explain is suspected, and every other one is reported at once.
func (r *run) fault(p place, err error) error {
	if !p.isChunk() && !isRootUsed(err) {
		r.metadataLost()
	}
	kind := kindOf(err)
	if kind != KindMissing && kind != KindDamaged {
		return r.line(p, r.fs.state.Epoch, kind, err)
	}
	if !p.isChunk() && r.lines.hasDamage(p) {
		return nil
	}
	r.batch.mu.Lock()
	defer r.batch.mu.Unlock()
	r.batch.places = append(r.batch.places, suspected{place: p, isDamaged: kind == KindDamaged})
	if len(r.batch.places) < maxSuspected {
		return nil
	}
	return r.settle()
}

// line reports a place, unless it is metadata that has its line already.
func (r *run) line(p place, epoch uint64, kind Kind, err error) error {
	if !p.isChunk() && !r.lines.isNew(p, kind.isDamage()) {
		return nil
	}
	f := Finding{Kind: kind, Epoch: epoch, Inode: p.inode, Ref: p.ref}
	if !p.isDir {
		f.Offset, f.Length = p.start, p.span
	}
	if kind != KindMissing && kind != KindDamaged {
		f.Err = err
	}
	return r.emit(f)
}

// lineMemory knows the places of metadata that gave a line. Metadata is read in more than
// one step, and one fault is to be reported once.
type lineMemory struct {
	mu        sync.Mutex
	wasDamage map[placeKey]bool
}

// placeKey has no name of a block: each file of a shared tree gets its own line.
type placeKey struct {
	inode inode.Number
	start uint64
	bits  uint8
	level int8
}

func (p place) key() placeKey {
	return placeKey{inode: p.inode, start: p.start, bits: p.bits, level: int8(p.level)}
}

// isNew reports whether p gets a line, and remembers it. Damage gets its line also after one
// that said that nothing is known.
func (l *lineMemory) isNew(p place, isDamage bool) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	key := p.key()
	wasDamage, isKnown := l.wasDamage[key]
	if isKnown && (wasDamage || !isDamage) {
		return false
	}
	if l.wasDamage == nil {
		l.wasDamage = make(map[placeKey]bool)
	}
	if isKnown || len(l.wasDamage) < maxLines {
		l.wasDamage[key] = isDamage
	}
	return true
}

func (l *lineMemory) hasDamage(p place) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.wasDamage[p.key()]
}

// suspected is a place whose block was missing or damaged when it was fetched.
type suspected struct {
	place     place
	isDamaged bool
}

// suspectedPlaces are those that are not settled yet. mu is held while they are, so a worker
// that finds another one waits, and there are never more than maxSuspected.
type suspectedPlaces struct {
	mu     sync.Mutex
	places []suspected
}

// settleAll is for the end of a step.
func (r *run) settleAll() error {
	r.batch.mu.Lock()
	defer r.batch.mu.Unlock()
	return r.settle()
}

// settle decides every place of the batch (ADR 0070 §6). The caller holds the lock of the
// batch. It does not use the context of a crew: if another worker ends the step meanwhile,
// what was found before is still reported. Only the end of ctx and a failure of report stop it.
func (r *run) settle() error {
	places := r.batch.places
	r.batch.places = nil
	if len(places) == 0 {
		return nil
	}
	if ended := r.reporting.Err(); ended != nil {
		return ended
	}
	info, err := r.refresh()
	if ended := r.reporting.Err(); ended != nil {
		return ended
	}
	if err != nil {
		if end := endOfRefresh(err); end != nil {
			return end
		}
		for _, s := range places {
			if err := r.line(s.place, r.fs.state.Epoch, KindUnchecked, err); err != nil {
				return err
			}
		}
		return nil
	}

	// Its own fetcher: the run may have ended because the store did not answer, and what
	// was collected is to be tried all the same.
	blocks := stepBlocks{fetcher: &fetcher{layer: r.layer}, gate: &r.gate}
	records, err := inode.NewFile(blocks, r.fs.codec)
	if err != nil {
		return fmt.Errorf("inspect: the inode file: %w", err)
	}
	s := &settlement{run: r, blocks: blocks, records: records, newest: info, isHeld: r.isHeldBy(info)}
	c := r.newCrew(r.reporting)
	err = c.run(func() error {
		for _, p := range places {
			if err := c.give(func(ctx context.Context) error { return s.decide(ctx, p) }); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	return blocks.noAnswer()
}

// refresh reads fsinfo. An answer that would end the run is asked for twice, so one wrong
// answer of the store does not end hours of work.
func (r *run) refresh() (*fsinfo.Info, error) {
	err := r.refreshOnce()
	if errors.Is(err, store.ErrNotFound) || IsDamage(err) {
		err = r.refreshOnce()
	}
	if err != nil {
		return nil, err
	}
	return r.fs.volume.Info(), nil
}

func (r *run) refreshOnce() error {
	r.gate.RLock()
	defer r.gate.RUnlock()
	_, err := r.fs.volume.Refresh(r.reporting)
	return err
}

// endOfRefresh is the end of the run for an error of refresh, or nil if the run goes on.
func endOfRefresh(err error) error {
	switch {
	case errors.Is(err, store.ErrNotFound):
		return &ending{err: err, isNoFsinfo: true}
	case errors.Is(err, volume.ErrOlder):
		return &ending{err: ErrReplaced}
	case IsDamage(err):
		return &ending{err: err}
	}
	return nil
}

// isHeldBy reports whether info still has the state of the run. The epoch alone is not
// enough: after a restore, another state can have the same number.
func (r *run) isHeldBy(info *fsinfo.Info) bool {
	state := r.fs.state
	if info.Epoch == state.Epoch && info.Active == state.Active {
		return true
	}
	for _, root := range info.Retained {
		if root.Epoch == state.Epoch && root.Version == 0 && root.File == state.Active {
			return true
		}
	}
	return false
}

// settlement is what the places of one batch are decided by.
type settlement struct {
	run     *run
	blocks  stepBlocks
	records *inode.File
	newest  *fsinfo.Info
	isHeld  bool // newest still has the state of the run
}

func (s *settlement) decide(ctx context.Context, was suspected) error {
	r, p := s.run, was.place
	// The epoch of a line is that of the state that names the block.
	epoch := r.fs.state.Epoch
	if !s.isHeld {
		ref, err := s.follow(ctx, p)
		if ended := ctx.Err(); ended != nil {
			return ended
		}
		if err == nil && ref != p.ref {
			err = errGoneChanged
			if was.isDamaged {
				err = errDamagedChanged
			}
		}
		if err != nil {
			return r.line(p, epoch, KindUnchecked, causeOf(err))
		}
		epoch = s.newest.Epoch
	}

	plaintext, err := s.blocks.Fetch(ctx, p.ref)
	if ended := ctx.Err(); err != nil && ended != nil {
		return ended
	}
	switch {
	case err != nil:
		return r.line(p, epoch, kindOf(err), causeOf(err))
	case !p.isChunk():
		return r.line(p, epoch, KindUnchecked, errSoundNow)
	case uint64(len(plaintext)) != p.span:
		return r.line(p, epoch, KindMalformed, &tree.MalformedError{Ref: p.ref, Rule: tree.RuleLeaf})
	}
	return nil
}

// causeOf is err for a line. The end of the run is no matter of one place.
func causeOf(err error) error {
	var end *ending
	if errors.As(err, &end) {
		return end.err
	}
	return err
}

// errFound ends a walk that has seen enough.
var errFound = errors.New("found")

// follow returns what the newest state names at p, and the zero Ref for nothing. An error
// says that the way there cannot be read.
func (s *settlement) follow(ctx context.Context, p place) (block.Ref, error) {
	r := s.run
	if p.inode == 0 {
		return s.followTree(ctx, tree.InodeFileLayout(), s.newest.Active.Tree, p)
	}
	raw, err := s.records.Read(ctx, s.newest.Active, p.inode)
	if err != nil {
		return block.Ref{}, err
	}
	state, record, err := r.fs.codec.Judge(p.inode, &raw)
	if err != nil {
		return block.Ref{}, err
	}
	if state != inode.StateUsed || (record.Type == vfs.TypeDir) != p.isDir {
		return block.Ref{}, nil
	}
	if p.isDir {
		return s.followDir(ctx, record.Dir, p)
	}
	return s.followTree(ctx, r.fs.data, record.Tree, p)
}

// followTree goes down to the offset and the level of p.
func (s *settlement) followTree(ctx context.Context, layout tree.Layout, root tree.Root, p place) (block.Ref, error) {
	trees, err := tree.New(s.blocks, layout)
	if err != nil {
		return block.Ref{}, err
	}
	var at block.Ref
	var fault error
	err = trees.Walk(ctx, root, p.start, func(it tree.Item) (bool, error) {
		if it.Err != nil {
			fault = it.Err
			return false, errFound
		}
		level := levelLeaf
		if it.Node {
			level = it.Level
		}
		if level > p.level {
			return true, nil
		}
		if level == p.level && it.Off == p.start {
			at = it.Ref
		}
		return false, errFound
	})
	if err == errFound {
		err = fault
	}
	return at, err
}

// followDir goes down to the range and the level of p.
func (s *settlement) followDir(ctx context.Context, root dir.Root, p place) (block.Ref, error) {
	dirs, err := dir.New(s.blocks, s.run.fs.volume.Sealer())
	if err != nil {
		return block.Ref{}, err
	}
	var at block.Ref
	var fault error
	err = dirs.Walk(ctx, root, func(it dir.Item) (bool, error) {
		switch {
		case it.Err != nil:
			fault = it.Err
			return false, errFound
		case !it.Range.Contains(p.start << cookieBits):
			return false, nil
		case it.Level > p.level:
			return true, nil
		case it.Level == p.level && it.Range == dir.Range{Start: p.start, Bits: p.bits}:
			at = it.Ref
		}
		return false, errFound
	})
	if err == errFound {
		err = fault
	}
	return at, err
}

// lastLook finds out whether the filesystem is still there. Without it, a bucket that went
// away after the last request of a run would be called sound.
func (r *run) lastLook() error {
	name := r.fs.bucket.name
	gone := ""
	for try := range 2 {
		err := r.refreshOnce()
		switch {
		case errors.Is(err, store.ErrNotFound):
			gone = seal.FsinfoObjectKey
			continue
		case try == 0 && IsDamage(err):
			continue
		case err != nil:
			if end := endOfRefresh(err); end != nil {
				return causeOf(end)
			}
			return err
		}
		_, err = r.fs.bucket.Head(r.ctx, seal.ConfigObjectKey)
		switch {
		case errors.Is(err, store.ErrNotFound):
			gone = seal.ConfigObjectKey
			continue
		case err != nil:
			return fmt.Errorf("%s: %s: %w", name, seal.ConfigObjectKey, err)
		}
		return nil
	}

	for _, kind := range [...]seal.Kind{seal.KindData, seal.KindIndirect} {
		objects, err := r.fs.bucket.List(r.ctx, kind.Prefix(), "", 1)
		if errors.Is(err, store.ErrNotFound) {
			break // a store says so of a bucket that does not exist
		}
		if err != nil {
			return fmt.Errorf("%s: the objects cannot be listed: %w", name, err)
		}
		if len(objects) == 0 {
			continue
		}
		if _, ok := blockDigits(objects[0].Key, kind); ok {
			return &lostError{text: fmt.Sprintf("%s: %s was in the bucket when the check began, and is gone now; restore it from a copy", name, gone)}
		}
	}
	return fmt.Errorf("%s: the filesystem was in the bucket when the check began, and is gone now", name)
}

// lostError matches volume.ErrLost, whose text would say the same thing twice.
type lostError struct{ text string }

func (e *lostError) Error() string { return e.text }
func (e *lostError) Unwrap() error { return volume.ErrLost }
