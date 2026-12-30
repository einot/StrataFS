package inspect

// The steps of a check, what it tells its caller, and what it returns.
//
// The steps need no state machine, by exemption E33 (docs/adr/exemptions.md): each has one
// caller, and their order is that of the statements in (*run).steps. E33 also covers the two
// marks of a run, that it is incomplete and that nothing can be counted: each is only ever
// set, and nothing clears it.
//
// Spec: docs/adr/0070-strata-only-mounts-and-strata-admin-describes-and-checks-a-filesystem.md §5, §6, §8, §9

import (
	"context"
	"errors"
	"fmt"
	"math"
	"sync"
	"sync/atomic"

	"strata/internal/block"
	"strata/internal/dir"
	"strata/internal/fsinfo"
	"strata/internal/inode"
	"strata/internal/tree"
)

const (
	defaultMemory  int64 = 1 << 30
	minMemory      int64 = 1 << 29
	maxMemory      int64 = 1 << 36
	defaultWorkers       = 32
	defaultLists         = 64

	// maxWanted is for how many inodes a path is looked for.
	maxWanted = 10_000

	// maxDefaultNames bounds the default of MaxNames where int has 32 bits: Memory/16 can be
	// more than an int holds there, and more than one slice can have. It is 2^26 names there,
	// which is the default for 1 GiB, and 2^58 where int has 64 bits, which no Memory reaches.
	maxDefaultNames = math.MaxInt/32 + 1
)

var (
	errTableFull    = errors.New("the filesystem has more objects than this check can hold, so their names were not judged; with more memory it can judge them")
	errManyNames    = errors.New("the filesystem names more chunks than this check can compare; with more memory it can compare more")
	errManySuspects = errors.New("more chunks seem to be missing than this check can look at; run it again after a repair, or with more memory")

	errSnapshots = errors.New("the filesystem has snapshots, which this release of strata does not know")
)

// resolved fills in the defaults, and judges what the caller gave.
func (o CheckOptions) resolved() (CheckOptions, error) {
	if o.Memory <= 0 {
		o.Memory = defaultMemory
	}
	if o.Memory < minMemory || o.Memory > maxMemory {
		return CheckOptions{}, ErrMemory
	}
	mostNames, mostTable := o.Memory/16, o.Memory/2
	if o.MaxNames <= 0 {
		o.MaxNames = int(min(mostNames, maxDefaultNames))
	}
	if o.MaxTable <= 0 {
		o.MaxTable = mostTable
	}
	if int64(o.MaxNames) > mostNames || o.MaxTable > mostTable {
		return CheckOptions{}, ErrMemory
	}
	if o.Workers <= 0 {
		o.Workers = defaultWorkers
	}
	if o.MaxLists <= 0 {
		o.MaxLists = defaultLists
	}
	return o, nil
}

// Check checks the state that Open found. It calls report for each finding, never twice at once. A
// nil error says that everything that o asks for was looked at, and not that it is sound: Damaged
// says that. An error of report is returned as it is, and so is ctx.Err(). A panic of report or of
// Progress is passed on. When Check has ended, no goroutine and no request of it runs.
//
// A nil report is allowed: the findings are then only counted. Check may be called again on the same
// Filesystem, one call after another, and never two at once.
func (f *Filesystem) Check(ctx context.Context, o CheckOptions, report func(Finding) error) (Result, error) {
	o, err := o.resolved()
	if err != nil {
		return Result{}, err
	}
	r, err := newRun(ctx, f, o, report)
	if err != nil {
		return Result{}, err
	}
	defer r.layer.Close()
	defer r.cancel()

	err = r.verdict(r.steps())
	r.result.Chunks = r.chunks.Load()
	r.result.HasAllPaths = !r.isWantedCut && r.paths == len(r.wanted)
	return r.result, err
}

// run is one call of Check.
type run struct {
	fs     *Filesystem
	o      CheckOptions
	report func(Finding) error

	// ctx ends with that of the caller, and also at a panic, so that no request holds up
	// the panic.
	ctx    context.Context
	cancel context.CancelFunc

	// reporting ends with ctx, and also once report has failed. It is for what is not in the
	// crew of a step, so that no request holds up the error of report.
	reporting     context.Context
	stopReporting context.CancelFunc

	layer *block.Layer
	// gate is held for reading during each request but those of a listing, and for writing
	// during a pass of StepList. A worker takes it with no other lock but that of the
	// suspected places or of the names, and none of those is taken while it is held.
	gate   sync.RWMutex
	blocks stepBlocks
	trees  *tree.Trees // of files and symlinks
	inodes *tree.Trees // the inode file
	dirs   *dir.Dirs

	lost     lostBlocks
	table    *table // of StepRecords and StepNames; nil after them
	names    nameTable
	suspects []uint64 // for StepLook, ascending
	lines    lineMemory
	batch    suspectedPlaces

	mostChunks uint64 // that the records which StepRecords read can name

	chunks atomic.Uint64 // for the Result
	losses atomic.Uint64 // parts of metadata that were not seen

	// The two marks of E33. isCounting changes only between two steps.
	isIncomplete atomic.Bool
	isUncounted  atomic.Bool
	isCounting   bool

	// out guards the calls of report and Progress, and the fields below. No other lock is
	// taken while it is held.
	out         sync.Mutex
	silenced    error // once report has failed, or one of the two has panicked
	result      Result
	wanted      map[inode.Number]struct{} // the inodes with a finding of damage
	isWantedCut bool                      // there are more
	paths       int                       // findings of KindPath
}

func newRun(ctx context.Context, f *Filesystem, o CheckOptions, report func(Finding) error) (*run, error) {
	sealer := f.volume.Sealer()
	layer, err := block.New(block.Options{
		Objects:    block.ReadOnly(f.bucket),
		Sealer:     sealer,
		Fetches:    o.Workers,
		FetchBytes: o.Memory / 4,
	})
	if err != nil {
		return nil, fmt.Errorf("inspect: the block layer: %w", err)
	}
	r := &run{
		fs:         f,
		o:          o,
		report:     report,
		layer:      layer,
		isCounting: true,
		wanted:     make(map[inode.Number]struct{}),
		result:     Result{Epoch: f.state.Epoch, Found: make(map[Kind]uint64)},
	}
	r.blocks = stepBlocks{fetcher: &fetcher{layer: layer}, gate: &r.gate}
	var treesErr, inodesErr, dirsErr error
	r.trees, treesErr = tree.New(r.blocks, f.data)
	r.inodes, inodesErr = tree.New(r.blocks, tree.InodeFileLayout())
	r.dirs, dirsErr = dir.New(r.blocks, sealer)
	if err := errors.Join(treesErr, inodesErr, dirsErr); err != nil {
		layer.Close()
		return nil, fmt.Errorf("inspect: the decoders: %w", err)
	}
	r.ctx, r.cancel = context.WithCancel(ctx)
	r.reporting, r.stopReporting = context.WithCancel(r.ctx)
	return r, nil
}

// newCrew is a crew for one step, or for a part of one. ctx is that of the run, or of the
// work that needs the crew.
func (r *run) newCrew(ctx context.Context) *crew {
	return newCrew(ctx, r.o.Workers, r.cancel)
}

// ending is an error that ends the run before its last step.
type ending struct {
	err        error
	canSettle  bool // the places that are suspected are settled first
	isReport   bool // err is that of report
	isNoFsinfo bool // fsinfo is gone, so the last look has the better words
}

func (e *ending) Error() string { return e.err.Error() }
func (e *ending) Unwrap() error { return e.err }

// steps runs the steps in their order. Each settles what it suspects before the next begins.
func (r *run) steps() error {
	if err := r.reportNewer(); err != nil {
		return err
	}
	if err := r.readRecords(); err != nil {
		return err
	}
	if err := r.readNames(); err != nil {
		return err
	}
	// Let go before the names of chunks take the same share of the memory.
	r.mostChunks = r.table.mostChunks
	r.table = nil
	r.isCounting = false
	if err := r.readFiles(); err != nil {
		return err
	}
	if len(r.suspects) > 0 {
		if err := r.lookAtChunks(); err != nil {
			return err
		}
		r.suspects = nil
	}
	return r.findPaths()
}

// reportNewer is for what fsinfo itself says of a later release.
func (r *run) reportNewer() error {
	state := r.fs.state
	if state.Level > fsinfo.KnownLevel {
		err := &fsinfo.LevelError{Level: state.Level}
		if err := r.emit(Finding{Kind: KindNewer, Epoch: state.Epoch, Err: err}); err != nil {
			return err
		}
	}
	if state.Snapshots != [256]byte{} {
		return r.emit(Finding{Kind: KindNewer, Epoch: state.Epoch, Err: errSnapshots})
	}
	return nil
}

// endStep settles what a step has suspected. err is that of the step.
func (r *run) endStep(err error) error {
	if err == nil {
		// The last blocks of the step can be the ones that fill the row.
		err = r.blocks.noAnswer()
	}
	if ended := r.ctx.Err(); ended != nil {
		return ended
	}
	if failed := r.reportFailure(); failed != nil {
		return failed // nobody would hear of what is settled
	}
	// Any other error that is no ending is a fault of strata, and says nothing against what
	// was found before it.
	if end, ok := err.(*ending); ok && !end.canSettle {
		return err
	}
	settled := r.settleAll()
	if err == nil {
		return settled
	}
	return err
}

// reportFailure is the ending by report, or nil. The error of a step does not say it for
// sure: a crew keeps its first error, and another worker can have ended the step while
// report ran.
func (r *run) reportFailure() *ending {
	r.out.Lock()
	defer r.out.Unlock()
	if end, ok := r.silenced.(*ending); ok && end.isReport {
		return end
	}
	return nil
}

// verdict is what Check returns. ended is the error that ended the steps.
func (r *run) verdict(ended error) error {
	if err := r.ctx.Err(); err != nil {
		return err
	}
	if failed := r.reportFailure(); failed != nil {
		return failed.err
	}
	end, isEnding := ended.(*ending)
	look := r.lastLook()
	if err := r.ctx.Err(); err != nil {
		return err
	}
	switch {
	case isEnding && end.isNoFsinfo && look != nil:
		return look
	case isEnding:
		return end.err
	case ended != nil:
		return ended
	case look != nil:
		return look
	case r.isIncomplete.Load():
		return ErrIncomplete
	}
	return nil
}

// metadataLost notes that something below a block or a record was not seen.
func (r *run) metadataLost() {
	r.losses.Add(1)
	r.isIncomplete.Store(true)
	if r.isCounting {
		r.isUncounted.Store(true)
	}
}

// emit counts a finding and reports it. After ctx has ended it does neither.
func (r *run) emit(f Finding) error {
	r.out.Lock()
	defer r.out.Unlock()
	if err := r.ctx.Err(); err != nil {
		return err
	}
	if r.silenced != nil {
		return r.silenced
	}
	switch f.Kind {
	case KindPath:
		r.paths++
	case KindNewer, KindUnchecked:
		r.isIncomplete.Store(true)
		r.result.Found[f.Kind]++
	default:
		r.result.Found[f.Kind]++
	}
	switch {
	case f.Kind == KindEntry:
		r.want(f.Directory) // what is wrong is in it, and the object can be sound or none
	case f.Kind.isDamage():
		r.want(f.Inode)
	}
	if r.report == nil {
		return nil
	}
	r.silenced = errStopped // stays if report panics
	if err := r.report(f); err != nil {
		r.silenced = &ending{err: err, isReport: true}
		r.stopReporting()
		return r.silenced
	}
	r.silenced = nil
	return nil
}

// want notes an inode whose path the report needs. The caller holds out.
func (r *run) want(n inode.Number) {
	if n == 0 {
		return // the inode file, or record 0, which is no object
	}
	if _, ok := r.wanted[n]; ok {
		return
	}
	if len(r.wanted) == maxWanted {
		r.isWantedCut = true
		return
	}
	r.wanted[n] = struct{}{}
}

// meter counts one pass of a step for Progress.
type meter struct {
	run *run
	at  Progress // guarded by run.out
}

// begin makes the first call of a pass. No request may run meanwhile.
func (r *run) begin(step Step, pass int, total uint64) *meter {
	m := &meter{run: r, at: Progress{Step: step, Pass: pass, Total: total}}
	r.out.Lock()
	defer r.out.Unlock()
	m.tell()
	return m
}

func (m *meter) advance(n uint64) {
	if n == 0 {
		return
	}
	m.run.out.Lock()
	defer m.run.out.Unlock()
	m.at.Done = addCapped(m.at.Done, n)
	m.tell()
}

// tell calls Progress. The caller holds out.
func (m *meter) tell() {
	r := m.run
	if r.o.Progress == nil || r.silenced != nil || r.ctx.Err() != nil {
		return
	}
	r.silenced = errStopped // stays if Progress panics
	r.o.Progress(m.at)
	r.silenced = nil
}

// addCapped is a+b, or the largest number if that wraps. The numbers of a hostile bucket can.
func addCapped(a, b uint64) uint64 {
	if a > math.MaxUint64-b {
		return math.MaxUint64
	}
	return a + b
}
