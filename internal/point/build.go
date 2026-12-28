package point

// Steps 2 and 3 of a point: what it has to store, made from the sealed set and the old
// blocks that the set holds.
//
// Spec: docs/adr/0068-a-call-that-must-be-durable-waits-for-a-consistency-point-that-it-shares.md §4, §5, §8, §13

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"sync"

	"strata/internal/block"
	"strata/internal/change"
	"strata/internal/dir"
	"strata/internal/inode"
	"strata/internal/tree"
)

var (
	errNoRecord     = errors.New("an object has changed contents and no changed record")
	errNoAttributes = errors.New("a new object has no attributes")
	errNotNew       = errors.New("the set and the stored record do not agree on whether the object is new")
	errNotRead      = errors.New("the read of a block of the inode file did not return")
)

// built is what a point has to store.
type built struct {
	root   inode.FileRecord // the new root
	change uint64           // Sealed.Counter
	blocks []tree.Block     // all new blocks, children first, each Ref once
}

// faultError is an error after which a second try would fail in the same way: a fault of
// strata, or a lost block (§5).
type faultError struct {
	number inode.Number // the object, or 0 for the inode file
	err    error
}

// Error names the object by its number alone.
func (e *faultError) Error() string {
	if e.number == 0 {
		return fmt.Sprintf("a point cannot make the new inode file: %v", e.err)
	}
	return fmt.Sprintf("a point cannot make the new contents or record of inode %d: %v", e.number, e.err)
}

// Unwrap returns the cause.
func (e *faultError) Unwrap() error {
	return e.err
}

// build is steps 2 and 3 of §4 for a set that Sets.Seal gave. It stores nothing and changes no set.
//
// Sets.End and Sets.GiveBack for z may come only after it has returned, since it reads
// the set.
//
// The error is ctx.Err() as it is if ctx has ended. It matches a *faultError if the mount
// must end. Any other is a store failure, and the point can be tried again.
func (p *Points) build(ctx context.Context, z *change.Sealed) (built, error) {
	return p.buildFrom(ctx, z, z.Held)
}

// buildFrom is build with the look-up of held blocks as an argument. Several goroutines
// call held at once.
func (p *Points) buildFrom(ctx context.Context, z *change.Sealed, held func(block.Ref) ([]byte, bool)) (built, error) {
	b, err := p.newBuilder(ctx, z, held)
	if err != nil {
		return built{}, &faultError{err: err}
	}
	// objects makes the lists of the set and lets go of them when it returns. The charge
	// of a changed record has no room for them beside the blocks that inodeFile makes (§8).
	// So neither b nor a result of objects may refer to them.
	changed, err := b.objects(z)
	if err != nil {
		return built{}, err
	}
	root, err := b.inodeFile(changed)
	if err != nil {
		return built{}, err
	}
	return built{root: root, change: z.Counter(), blocks: b.blocks}, nil
}

// builder is one build. Its goroutines change only what findings has.
type builder struct {
	ctx context.Context
	at  inode.FileRecord // the stored root

	codec      inode.Codec
	file       *inode.File
	dataTrees  *tree.Trees
	inodeTrees *tree.Trees
	dirs       *dir.Dirs

	found findings

	blocks []tree.Block
	listed map[block.Ref]struct{} // what is in blocks
}

func (p *Points) newBuilder(ctx context.Context, z *change.Sealed, held func(block.Ref) ([]byte, bool)) (*builder, error) {
	from := &heldFirst{
		held:   held,
		blocks: p.blocks,
		log:    p.log,
		set:    z.Number(),
		warned: make(map[block.Ref]struct{}),
	}
	b := &builder{
		ctx:    ctx,
		at:     z.Root(),
		found:  findings{ctx: ctx},
		listed: make(map[block.Ref]struct{}),
	}
	var err error
	if b.codec, err = inode.NewCodec(p.layout); err != nil {
		return nil, err
	}
	if b.file, err = inode.NewFile(from, b.codec); err != nil {
		return nil, err
	}
	if b.dataTrees, err = tree.New(from, p.layout); err != nil {
		return nil, err
	}
	if b.inodeTrees, err = tree.New(from, tree.InodeFileLayout()); err != nil {
		return nil, err
	}
	if b.dirs, err = dir.New(from, p.hasher); err != nil {
		return nil, err
	}
	return b, nil
}

// add puts blocks at the end of the list. A Ref that comes twice stays at its first
// place, so children stay before their parents.
func (b *builder) add(blocks []tree.Block) {
	for _, one := range blocks {
		if _, ok := b.listed[one.Ref]; ok {
			continue
		}
		b.listed[one.Ref] = struct{}{}
		b.blocks = append(b.blocks, one)
	}
}

// objects makes the new contents and the new record of each changed object, 8 objects at
// once, which is the number of tree.Each. The blocks of the contents go to b.
func (b *builder) objects(z *change.Sealed) ([]inode.Changed, error) {
	records, files, dirs := z.Records(), z.Files(), z.Dirs()
	o := &objects{
		builder:    b,
		records:    records,
		files:      files,
		dirs:       dirs,
		changed:    make([]inode.Changed, len(records)),
		fileBlocks: make([][]tree.Block, len(files)),
		dirBlocks:  make([][]tree.Block, len(dirs)),
		olds:       make(map[uint64]*oldBlock),
	}
	o.findStrays()
	err := tree.Each(b.ctx, len(records), func(_ context.Context, i int) error {
		// An error goes to found and not to Each, which would cancel the others.
		if b.found.hasAny() || b.ctx.Err() != nil {
			return nil
		}
		if number, err := o.build(b.ctx, i); err != nil {
			b.found.add(number, err)
		}
		return nil
	})
	if err != nil {
		b.found.add(0, err) // a goroutine ended before its work
	}
	// This has also the end of ctx, after which some objects were left out.
	if err := b.found.result(); err != nil {
		return nil, err
	}
	o.join()
	return o.changed, nil
}

// inodeFile makes the new inode file. The number of each fault here is 0.
func (b *builder) inodeFile(changed []inode.Changed) (inode.FileRecord, error) {
	fail := func(err error) (inode.FileRecord, error) {
		b.found.add(0, err)
		return inode.FileRecord{}, b.found.result()
	}
	if err := b.ctx.Err(); err != nil {
		return inode.FileRecord{}, err
	}
	e, inodes, bytes, err := b.file.Edit(b.ctx, b.at, changed)
	if err != nil {
		return fail(err)
	}
	if err := b.ctx.Err(); err != nil {
		return inode.FileRecord{}, err
	}
	root, blocks, err := b.inodeTrees.Splice(b.ctx, b.at.Tree, e)
	if err != nil {
		return fail(err)
	}
	if err := b.inodeTrees.Check(b.ctx, b.at.Tree, e, root, blocks); err != nil {
		return fail(err)
	}
	b.add(blocks)
	return inode.FileRecord{Tree: root, Inodes: inodes, Bytes: bytes}, nil
}

// objects is the pass over the changed objects. It alone has the lists of the set, and
// nobody may change them. Each list ascends by number.
type objects struct {
	*builder
	records []change.SealedRecord
	files   []change.SealedFile
	dirs    []change.SealedDir

	// changed has a place for each of records. No stored record is kept beside it: the
	// charge of a changed record has no room for that (§8).
	changed []inode.Changed

	// The new blocks of each of files and of dirs, until all are there and join can put
	// them in order. That is 24 bytes for each object with contents.
	fileBlocks, dirBlocks [][]tree.Block

	// olds has the blocks of the inode file that some objects still need. An object goes
	// away from its block when it has its own record. tree.Each takes the objects in
	// ascending order, so a block is here only while one of at most 8 running objects
	// needs it, or if it is the one where the next object is. So there are at most 9.
	mu   sync.Mutex
	olds map[uint64]*oldBlock // by index
}

// oldBlock is one block of the stored inode file, which all objects in it share.
type oldBlock struct {
	left int // how many changed records in it were not taken yet. The mu of objects guards it

	once  sync.Once // reads the block
	block *inode.Block
	err   error
}

// findStrays notes contents of an object that has no changed record. Nothing would
// store them.
func (o *objects) findStrays() {
	for i := range o.files {
		o.findStray(o.files[i].Number)
	}
	for i := range o.dirs {
		o.findStray(o.dirs[i].Number)
	}
}

func (o *objects) findStray(n inode.Number) {
	if i := o.firstRecord(n); i == len(o.records) || o.records[i].Number != n {
		o.found.add(n, errNoRecord)
	}
}

// firstRecord is the index of the first record whose number is n or higher.
func (o *objects) firstRecord(n inode.Number) int {
	return sort.Search(len(o.records), func(i int) bool { return o.records[i].Number >= n })
}

// build makes the contents and the record of object i. The number is that of the fault,
// if the error is one.
func (o *objects) build(ctx context.Context, i int) (inode.Number, error) {
	set := &o.records[i]
	n := set.Number
	old, err := o.oldRecord(ctx, n)
	if err != nil {
		return 0, err
	}
	state, r, err := o.codec.Judge(n, &old)
	if err != nil {
		return n, err
	}
	raw, err := o.newRecord(ctx, set, state, r, &old)
	if err != nil {
		return n, err
	}
	o.changed[i] = inode.Changed{Number: n, Raw: raw}
	return n, nil
}

// newRecord makes the new contents of an object, and returns its new record. r is the
// stored one, and zero if state is StateFree. old is its bytes.
//
// TLA+: docs/tla/TreeData.tla SwapDoubt, End
func (o *objects) newRecord(ctx context.Context, set *change.SealedRecord, state inode.State, r inode.Record, old *inode.Raw) (inode.Raw, error) {
	n := set.Number
	isNew := state == inode.StateFree
	switch {
	case set.IsFree && isNew:
		return inode.Raw{}, nil // the set made the object and freed it
	case set.IsFree:
		return o.codec.Release(n, old)
	case set.HasRecord:
		contents, names := r.Tree, r.Dir
		r = set.Record
		r.Tree, r.Dir = contents, names
	case isNew:
		return inode.Raw{}, errNoAttributes
	}

	if i := sort.Search(len(o.files), func(i int) bool { return o.files[i].Number >= n }); i < len(o.files) && o.files[i].Number == n {
		f := &o.files[i]
		if f.IsNew != isNew {
			return inode.Raw{}, errNotNew
		}
		root, blocks, err := o.dataTrees.Splice(ctx, r.Tree, f.Edit)
		if err != nil {
			return inode.Raw{}, err
		}
		if err := o.dataTrees.Check(ctx, r.Tree, f.Edit, root, blocks); err != nil {
			return inode.Raw{}, err
		}
		r.Tree, o.fileBlocks[i] = root, blocks
	}
	if i := sort.Search(len(o.dirs), func(i int) bool { return o.dirs[i].Number >= n }); i < len(o.dirs) && o.dirs[i].Number == n {
		d := &o.dirs[i]
		if d.IsNew != isNew {
			return inode.Raw{}, errNotNew
		}
		root, blocks, err := o.builder.dirs.Splice(ctx, r.Dir, d.Changes)
		if err != nil {
			return inode.Raw{}, err
		}
		if err := o.builder.dirs.Check(ctx, r.Dir, d.Changes, root, blocks); err != nil {
			return inode.Raw{}, err
		}
		r.Dir, o.dirBlocks[i] = root, blocks
	}

	if isNew {
		return o.codec.Allocate(n, old, r)
	}
	return o.codec.Change(n, old, r)
}

// oldRecord returns the stored bytes of record n, which is in records. The first object
// of a block reads the block for all others.
func (o *objects) oldRecord(ctx context.Context, n inode.Number) (inode.Raw, error) {
	index := uint64(n) / inode.PerBlock
	old := o.share(index)
	defer o.leave(index, old)
	old.once.Do(func() {
		old.err = errNotRead // for the others, if the read panics
		old.block, old.err = o.file.ReadBlock(ctx, o.at, index)
	})
	if old.err != nil {
		return inode.Raw{}, old.err
	}
	return old.block[uint64(n)%inode.PerBlock], nil
}

// share returns the entry of a block, and makes it for the first object that asks.
func (o *objects) share(index uint64) *oldBlock {
	o.mu.Lock()
	defer o.mu.Unlock()
	old := o.olds[index]
	if old == nil {
		first := inode.Number(index * inode.PerBlock)
		old = &oldBlock{left: o.firstRecord(first+inode.PerBlock) - o.firstRecord(first)}
		o.olds[index] = old
	}
	return old
}

// leave says that one object has its record. The last one lets go of the block.
func (o *objects) leave(index uint64, old *oldBlock) {
	o.mu.Lock()
	defer o.mu.Unlock()
	old.left--
	if old.left == 0 {
		delete(o.olds, index)
	}
}

// join puts the blocks of all objects in the list, by ascending number. So the list is
// the same for each build of one set, whichever object was ready first.
func (o *objects) join() {
	total := 0
	for _, blocks := range o.fileBlocks {
		total += len(blocks)
	}
	for _, blocks := range o.dirBlocks {
		total += len(blocks)
	}
	// An append that grows the list would need room for a second one.
	o.blocks = make([]tree.Block, 0, total)

	i, j := 0, 0
	for i < len(o.files) || j < len(o.dirs) {
		if j == len(o.dirs) || i < len(o.files) && o.files[i].Number < o.dirs[j].Number {
			o.add(o.fileBlocks[i])
			o.fileBlocks[i] = nil
			i++
		} else {
			o.add(o.dirBlocks[j])
			o.dirBlocks[j] = nil
			j++
		}
	}
}

// findings is what has gone wrong in a build so far.
type findings struct {
	ctx context.Context // that of build

	mu    sync.Mutex
	fault *faultError // the one with the lowest number, or nil
	other error       // the first store failure or end of ctx, or nil
}

// add notes an error. number counts only if it is a fault.
func (f *findings) add(number inode.Number, err error) {
	isFault := f.isFault(err)
	f.mu.Lock()
	defer f.mu.Unlock()
	switch {
	case isFault && (f.fault == nil || number < f.fault.number):
		f.fault = &faultError{number: number, err: err}
	case !isFault && f.other == nil:
		f.other = err
	}
}

// isFault says whether a second try would give err again.
func (f *findings) isFault(err error) bool {
	// The type comes first: a timeout of the store matches context.DeadlineExceeded too.
	var failed *block.Error
	if errors.As(err, &failed) {
		return isLost(err) || errors.Is(err, block.ErrInvalid)
	}
	end := f.ctx.Err()
	return end == nil || !errors.Is(err, end)
}

func (f *findings) hasAny() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.fault != nil || f.other != nil
}

// result is the error that counts: a fault, then the end of ctx, then a store failure.
func (f *findings) result() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.fault != nil {
		return f.fault
	}
	if err := f.ctx.Err(); err != nil {
		return err
	}
	return f.other
}
