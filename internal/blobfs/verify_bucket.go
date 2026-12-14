package blobfs

// The check of a whole bucket: that every chunk that the namespace names is
// there, and sound. Like the code in inspect.go it only reads, and it reads in
// an order that does not take a live mount's commits and prune passes for
// damage.
//
// Spec: docs/adr/0046-admin-commands-read-the-bucket-and-never-write-it.md §3, §4, §7

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"maps"
	"math"
	"slices"
	"strings"
	"sync"
	"sync/atomic"

	"strata/internal/store"
)

// VerifyOptions says what Verify checks beside the current namespace.
type VerifyOptions struct {
	All      bool // check the older snapshots too
	Contents bool // fetch every chunk, and compare its bytes with its name
	// Progress, if it is not nil, is called after each listing part and after
	// each batch of chunks.
	Progress func(step VerifyStep, done, total int)
}

// VerifyStep is a step of Verify that can take long.
type VerifyStep string

const (
	// StepList counts listing parts.
	StepList VerifyStep = "list chunks"
	// StepFetch counts chunks: done is how many were fetched and not put back.
	// Chunks are put back after the last batch of a snapshot, for another one
	// to fetch again, so done can fall then. It never passes total.
	StepFetch VerifyStep = "fetch chunks"
)

// FindingKind says what a Finding is about.
type FindingKind string

const (
	// FindingMissing means that the bucket does not hold the chunk.
	FindingMissing FindingKind = "missing"
	// FindingWrongSize means that the bucket holds another number of bytes
	// under the chunk's name.
	FindingWrongSize FindingKind = "wrong-size"
	// FindingCorrupt means that the bucket holds other bytes of the right
	// length under the chunk's name.
	FindingCorrupt FindingKind = "corrupt"
	// FindingNamespace means that a snapshot that passed its checks holds a
	// namespace that contradicts itself.
	FindingNamespace FindingKind = "namespace"
	// FindingSnapshot means that an older snapshot is damaged.
	FindingSnapshot FindingKind = "snapshot"
	// FindingUnchecked means that nothing is known about the chunk. It is not
	// damage.
	FindingUnchecked FindingKind = "unchecked"
)

// Finding is one line of the report. A damaged chunk gives one Finding for each
// file that uses it.
type Finding struct {
	Kind  FindingKind
	Epoch uint64 // of the snapshot that names the chunk, or that is damaged

	// For missing, wrong-size, corrupt and unchecked.
	Chunk string // the hash
	Size  uint32 // the length that the namespace gives
	Found int    // the length that the bucket holds, for wrong-size alone

	// For missing, wrong-size and corrupt.
	File   string // the path from the root, "" if no path reaches the inode
	Inode  uint64
	Offset uint64 // of the chunk's first place in the file, in bytes
	Places int    // how many times the file uses the chunk

	Key string // the snapshot's key, for snapshot alone
	Err error  // why, for namespace, snapshot and unchecked
}

// VerifyResult counts what Verify looked at and what it found.
type VerifyResult struct {
	Epoch     uint64 // of the current snapshot when the run started
	Snapshots int    // the snapshots whose chunks were collected
	Chunks    int    // the distinct chunks that they name

	// Distinct chunks, however many files use them.
	Missing, WrongSize, Corrupt, Unchecked int

	Namespace        int // findings of this kind
	DamagedSnapshots int
}

// Damaged reports whether a finding other than unchecked was made.
func (v VerifyResult) Damaged() bool {
	return v.Missing > 0 || v.WrongSize > 0 || v.Corrupt > 0 || v.Namespace > 0 || v.DamagedSnapshots > 0
}

const (
	// verifyWorkers is how many chunks are fetched at once, and so how many are
	// held in memory.
	verifyWorkers = 8
	// verifyBatch is how many chunks are fetched between two looks at the
	// snapshot that names them. A batch with this many unchecked chunks, those
	// that were put back included, ends the run.
	verifyBatch = 64
	// verifyTries is how many snapshots are tried for one batch, when each is
	// pruned while the batch is fetched.
	verifyTries = 3
)

// errEachPruned is why a chunk is unchecked after verifyTries.
var errEachPruned = errors.New("each snapshot that names the chunk was pruned while it was checked")

// Verify checks the chunks that the current snapshot names, and what opts adds
// to that, and calls report for each finding, from the calling goroutine.
//
// A nil error means that everything was checked. With any other, the result
// holds what was found before it. An error from report ends the run and is
// returned unchanged.
//
// Spec: docs/adr/0046-admin-commands-read-the-bucket-and-never-write-it.md §3, §4, §7
func Verify(ctx context.Context, r store.Reader, opts VerifyOptions, report func(Finding) error) (VerifyResult, error) {
	cur, err := loadCurrent(ctx, r)
	if err != nil {
		return VerifyResult{}, err
	}
	v := &bucketCheck{r: r, opts: opts, report: report, left: make(map[chunkSum]uint32)}
	v.res.Epoch = cur.rp.Epoch
	err = v.run(ctx, newNamespace(cur.rp.Snapshot, cur.rp.Epoch, cur.snap))
	return v.res, err
}

// chunkSum is the hash that names a chunk. It takes half the memory of its text.
type chunkSum [sha256.Size]byte

// parseChunkSum returns the hash that s, a chunk's name, is the text of.
func parseChunkSum(s string) (sum chunkSum, ok bool) {
	if len(s) != 2*len(sum) || !isLowerHex(s) {
		return sum, false
	}
	_, err := hex.Decode(sum[:], []byte(s))
	return sum, err == nil
}

// bucketCheck is one run of Verify.
type bucketCheck struct {
	r      store.Reader
	opts   VerifyOptions
	report func(Finding) error
	res    VerifyResult

	// left holds the chunks that are not accounted for yet, with the length
	// that the first snapshot to name each one gave.
	left map[chunkSum]uint32

	// putBack holds the chunks that were not sound, and that the snapshot at
	// hand no longer answers for, because it was pruned. They go back into left
	// when its walk is over, since a snapshot still to come can name them too
	// (ADR 0046 §4).
	putBack []wantedChunk

	// unanswered holds the chunks of the batch at hand that were put back
	// because they are unchecked. They are counted and reported only if the
	// batch ends the run, since no later snapshot is then asked for them.
	unanswered []chunkFault

	// done and total are what StepFetch reports. total is the size of left when
	// the fetches begin, and done is how many of those chunks were fetched and
	// not put back, so it never passes total.
	done, total int
}

// run checks the bucket, cur being its current namespace.
//
// Spec: docs/adr/0051-what-a-bucket-says-is-checked-before-it-is-used.md §2
func (v *bucketCheck) run(ctx context.Context, cur *namespace) error {
	older, err := v.collectAll(ctx, cur)
	v.res.Chunks = len(v.left)
	if err != nil {
		return err
	}

	// With Contents each chunk is fetched anyway, so a listing would add nothing.
	if !v.opts.Contents {
		if err := v.dropListed(ctx); err != nil {
			return err
		}
	}

	v.total = len(v.left)
	if err := v.fetchNamedBy(ctx, cur, true); err != nil {
		return err
	}
	for _, key := range older {
		if len(v.left) == 0 {
			break
		}
		ns, damage, err := v.load(ctx, key)
		if err != nil {
			return err
		}
		if damage != nil {
			return damage
		}
		if ns == nil {
			continue
		}
		if err := v.fetchNamedBy(ctx, ns, false); err != nil {
			return err
		}
	}
	// No snapshot that was collected and is still found names what is left now,
	// the chunks that were put back included, so it is dropped if the bucket
	// itself is still there (ADR 0046 §4).

	if v.res.Unchecked > 0 {
		return v.uncheckedError()
	}

	// An older snapshot that is not found counts as pruned, but a deleted
	// bucket and an unmounted disk give store.ErrNotFound too. No mount deletes
	// the root pointer, so it tells them apart. What it holds does not matter: a
	// mount can have moved it.
	_, err = v.r.Get(rootLimit(ctx), rootKey)
	if errors.Is(err, store.ErrNotFound) {
		return judgeRootless(ctx, v.r)
	}
	if err != nil {
		return fmt.Errorf("read root pointer: %w", err)
	}
	return nil
}

func (v *bucketCheck) uncheckedError() error {
	return fmt.Errorf("blobfs: chunks that could not be checked: %d", v.res.Unchecked)
}

func (v *bucketCheck) progress(step VerifyStep, done, total int) {
	if v.opts.Progress != nil {
		v.opts.Progress(step, done, total)
	}
}

// collectAll collects cur and, if the options ask for it, every other snapshot.
// It returns the keys of those others that were collected, newest first.
func (v *bucketCheck) collectAll(ctx context.Context, cur *namespace) (older []string, err error) {
	if err := v.collect(cur); err != nil {
		return nil, err
	}
	if !v.opts.All {
		return nil, nil
	}

	listed, err := v.r.List(ctx, snapshotPrefix, "", 0)
	if err != nil {
		return nil, fmt.Errorf("list snapshots: %w", err)
	}
	for _, o := range slices.Backward(listed) {
		epoch, ok := snapshotKeyEpoch(o.Key)
		if !ok || o.Key == cur.key {
			continue
		}
		ns, damage, err := v.load(ctx, o.Key)
		if err != nil {
			return nil, err
		}
		if damage != nil {
			v.res.DamagedSnapshots++
			if err := v.report(Finding{Kind: FindingSnapshot, Epoch: epoch, Key: o.Key, Err: damage}); err != nil {
				return nil, err
			}
			continue
		}
		if ns == nil {
			continue
		}
		if err := v.collect(ns); err != nil {
			return nil, err
		}
		older = append(older, o.Key)
	}
	return older, nil
}

// load reads the snapshot under key, which is not the current one. It returns
// nil three times if the snapshot was pruned. damage says what is wrong with
// its bytes, and err that they could not be read.
func (v *bucketCheck) load(ctx context.Context, key string) (ns *namespace, damage, err error) {
	raw, err := v.r.Get(ctx, key)
	if errors.Is(err, store.ErrNotFound) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, fmt.Errorf("read snapshot %s: %w", key, err)
	}
	snap, err := checkSnapshotAlone(key, raw)
	if err != nil {
		return nil, integrityError(err), nil
	}
	epoch, _ := snapshotKeyEpoch(key)
	return newNamespace(key, epoch, snap), nil, nil
}

// collect puts the chunks that ns names into left, and reports where ns
// contradicts itself.
//
// An inode that no entry names is no finding, since older builds left such
// inodes, and a mount keeps them with their chunks (ADR 0046 §4).
func (v *bucketCheck) collect(ns *namespace) error {
	v.res.Snapshots++

	// One line for each text: a file can use the same wrong chunk many times.
	said := make(map[string]bool)
	find := func(format string, args ...any) error {
		err := fmt.Errorf(format, args...)
		if said[err.Error()] {
			return nil
		}
		said[err.Error()] = true
		v.res.Namespace++
		return v.report(Finding{Kind: FindingNamespace, Epoch: ns.epoch, Err: err})
	}

	if !ns.snap.Inodes[rootInodeID].isDir() {
		if err := find("the root inode is not a directory"); err != nil {
			return err
		}
	}
	// The root has its place without an entry, so one entry is one too many.
	named := map[uint64]bool{rootInodeID: true}
	for _, id := range ns.ids {
		n := ns.snap.Inodes[id]
		if n.isDir() {
			for _, name := range slices.Sorted(maps.Keys(n.Entries)) {
				child := n.Entries[name]
				target, ok := ns.snap.Inodes[child]
				if !ok {
					if err := find("directory inode %d has the entry %q, which names no inode", id, name); err != nil {
						return err
					}
					continue
				}
				if !target.isDir() {
					continue
				}
				if named[child] {
					if err := find("directory inode %d has more than one name", child); err != nil {
						return err
					}
				}
				named[child] = true
			}
		}
		for _, c := range n.Chunks {
			if c.isHole() {
				continue
			}
			sum, ok := parseChunkSum(c.Hash)
			if !ok {
				if err := find("inode %d names a chunk %q, which is not a hash", id, c.Hash); err != nil {
					return err
				}
				continue
			}
			size, seen := v.left[sum]
			if !seen {
				v.left[sum] = c.Size
				continue
			}
			if size != c.Size {
				if err := find("chunk %s has the size %d in inode %d, and another size elsewhere", c.Hash, c.Size, id); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

// dropListed removes from left each chunk that a listing shows with the right
// length. What stays is only suspected: a listing can be older than a commit
// or a deletion, so a fetch decides.
//
// The listing is split so that each part is small and progress can be shown.
func (v *bucketCheck) dropListed(ctx context.Context) error {
	const digits = "0123456789abcdef"
	for i := range len(digits) {
		// Checked here too, since a store need not look at ctx.
		if err := ctx.Err(); err != nil {
			return err
		}
		listed, err := v.r.List(ctx, chunkPrefix+digits[i:i+1], "", 0)
		if err != nil {
			return fmt.Errorf("list chunks: %w", err)
		}
		for _, o := range listed {
			sum, ok := parseChunkSum(strings.TrimPrefix(o.Key, chunkPrefix))
			if !ok {
				continue
			}
			if size, ok := v.left[sum]; ok && int64(size) == o.Size {
				delete(v.left, sum)
			}
		}
		v.progress(StepList, i+1, len(digits))
	}
	return nil
}

// wantedChunk is a chunk that was taken out of left to be fetched.
type wantedChunk struct {
	sum  chunkSum
	name string // the text of sum
	size uint32
}

// fetchNamedBy fetches each chunk in left that ns names. current says that ns
// is the namespace that the root pointer named when the run started.
func (v *bucketCheck) fetchNamedBy(ctx context.Context, ns *namespace, current bool) error {
	// A current snapshot that is pruned meanwhile gives its place to the one
	// after it, which files are then named from. The walk stays with ns, whose
	// chunks are the ones in left.
	namer := ns
	var err error
	batch := make([]wantedChunk, 0, verifyBatch)
	for _, id := range ns.ids {
		if len(v.left) == 0 {
			break
		}
		for _, c := range ns.snap.Inodes[id].Chunks {
			sum, ok := parseChunkSum(c.Hash)
			if !ok {
				continue
			}
			size, ok := v.left[sum]
			if !ok {
				continue
			}
			delete(v.left, sum)
			batch = append(batch, wantedChunk{sum: sum, name: c.Hash, size: size})
			if len(batch) < verifyBatch {
				continue
			}
			if namer, err = v.checkBatch(ctx, namer, current, batch); err != nil {
				return err
			}
			batch = batch[:0]
		}
	}
	if len(batch) > 0 {
		if _, err = v.checkBatch(ctx, namer, current, batch); err != nil {
			return err
		}
	}

	// Not before the walk is over, which would take them again.
	for _, c := range v.putBack {
		v.left[c.sum] = c.size
	}
	v.done -= len(v.putBack)
	v.putBack = nil
	return nil
}

// checkBatch settles one batch, and returns the namespace to name files from
// after it. It ends the run if ctx is done, or if a whole batch of verifyBatch
// chunks is unchecked: the bucket is then not answering. Those that were put
// back count for this too, and are reported if it ends the run. Unchecked chunks
// do not add up over batches, so that a few errors do not end a long run.
func (v *bucketCheck) checkBatch(ctx context.Context, ns *namespace, current bool, batch []wantedChunk) (*namespace, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	before := v.res.Unchecked
	v.unanswered = nil
	ns, err := v.settle(ctx, ns, current, batch)
	if err != nil {
		return nil, err
	}
	v.done += len(batch)
	v.progress(StepFetch, v.done, v.total)
	if v.res.Unchecked-before+len(v.unanswered) < verifyBatch {
		return ns, nil
	}
	for _, f := range v.unanswered {
		v.res.Unchecked++
		// The snapshot that named the chunk was pruned, so the epoch is the one
		// that the run started with.
		if err := v.report(Finding{Kind: FindingUnchecked, Epoch: v.res.Epoch, Chunk: f.name, Size: f.size, Err: f.err}); err != nil {
			return nil, err
		}
	}
	return nil, v.uncheckedError()
}

// settle fetches the chunks of one batch and reports what is wrong with them.
//
// A chunk that is absent is missing only if a snapshot that names it is still
// there after the fetch, because a chunk outlives every snapshot that names it
// (ADR 0046 §3, R4).
func (v *bucketCheck) settle(ctx context.Context, ns *namespace, current bool, batch []wantedChunk) (*namespace, error) {
	for try := 1; ; try++ {
		outcomes := fetchChunks(ctx, v.r, batch)
		if err := ctx.Err(); err != nil {
			// The outcomes can be the cancellation's, and not the bucket's.
			return nil, err
		}
		var absent []wantedChunk
		var faults []chunkFault
		for i, o := range outcomes {
			switch o.kind {
			case "":
			case FindingMissing:
				absent = append(absent, batch[i])
			default:
				faults = append(faults, chunkFault{batch[i], o})
			}
		}
		if err := v.reportFaults(ns, faults); err != nil {
			return nil, err
		}
		if len(absent) == 0 {
			return ns, nil
		}

		_, err := v.r.Head(ctx, ns.key)
		switch {
		case err == nil:
			return ns, v.reportFaults(ns, faultsOf(absent, outcome{kind: FindingMissing}))
		case !errors.Is(err, store.ErrNotFound):
			if ctxErr := ctx.Err(); ctxErr != nil {
				return nil, ctxErr
			}
			return ns, v.reportFaults(ns, faultsOf(absent, outcome{kind: FindingUnchecked, err: err}))
		case !current:
			v.putBack = append(v.putBack, absent...)
			return ns, nil
		case try == verifyTries:
			return ns, v.reportFaults(ns, faultsOf(absent, outcome{kind: FindingUnchecked, err: errEachPruned}))
		}

		cur, err := loadCurrent(ctx, v.r)
		if err != nil {
			return nil, err
		}
		ns = newNamespace(cur.rp.Snapshot, cur.rp.Epoch, cur.snap)
		uses := ns.uses(absent)
		batch = nil
		for _, c := range absent {
			if len(uses[c.name]) > 0 {
				batch = append(batch, c)
			} else {
				v.putBack = append(v.putBack, c)
			}
		}
		if len(batch) == 0 {
			return ns, nil
		}
	}
}

// outcome is what a fetch of one chunk showed. Its zero value is a sound chunk.
type outcome struct {
	kind  FindingKind
	found int   // the length, for wrong-size
	err   error // why, for unchecked
}

// chunkFault is a chunk that is not sound, and what is wrong with it.
type chunkFault struct {
	wantedChunk
	outcome
}

// faultsOf gives each of chunks the same outcome.
func faultsOf(chunks []wantedChunk, o outcome) []chunkFault {
	faults := make([]chunkFault, 0, len(chunks))
	for _, c := range chunks {
		faults = append(faults, chunkFault{c, o})
	}
	return faults
}

// fetchChunks fetches every chunk of batch, and returns when all are done. An
// outcome has the index of its chunk.
func fetchChunks(ctx context.Context, r store.Reader, batch []wantedChunk) []outcome {
	outcomes := make([]outcome, len(batch))
	var next atomic.Int64
	var wg sync.WaitGroup
	for range min(verifyWorkers, len(batch)) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				i := int(next.Add(1)) - 1
				if i >= len(batch) {
					return
				}
				outcomes[i] = fetchChunk(ctx, r, batch[i])
			}
		}()
	}
	wg.Wait()
	return outcomes
}

// fetchChunk fetches c and judges its bytes. After wrong bytes or an error it
// fetches once more.
//
// Wrong bytes are damage only if they came twice, so that a bad transfer is not
// called a bad object. An error gets a second try for a fault that outlasts the
// S3 client's own tries, which since ADR 0050 cover a body that breaks off too.
//
// It is a Get also where only the length is in doubt: an S3 Head gives the
// length 0 when the reply has no Content-Length.
//
// Spec: docs/adr/0046-admin-commands-read-the-bucket-and-never-write-it.md §4
// Spec: docs/adr/0051-what-a-bucket-says-is-checked-before-it-is-used.md §2
func fetchChunk(ctx context.Context, r store.Reader, c wantedChunk) outcome {
	_, sound, first := c.get(ctx, r)
	switch {
	case errors.Is(first, store.ErrNotFound):
		return outcome{kind: FindingMissing}
	case sound:
		return outcome{}
	case ctx.Err() != nil:
		// settle drops the outcomes of a cancelled batch.
		return outcome{kind: FindingUnchecked, err: ctx.Err()}
	}

	found, sound, err := c.get(ctx, r)
	switch {
	case errors.Is(err, store.ErrNotFound):
		return outcome{kind: FindingMissing}
	case err != nil:
		return outcome{kind: FindingUnchecked, err: err}
	case sound:
		return outcome{}
	case first != nil:
		return outcome{kind: FindingUnchecked, err: first}
	case !c.fits(found):
		return outcome{kind: FindingWrongSize, found: found}
	}
	return outcome{kind: FindingCorrupt}
}

// get fetches the object under c's name, and returns its length and whether it
// is c: of c's length, and hashing to its name. An object longer than c is not
// read whole. It is no error but other bytes, and found is then the length that
// the store gave, or the least that it can be.
//
// Spec: docs/adr/0051-what-a-bucket-says-is-checked-before-it-is-used.md §2
func (c wantedChunk) get(ctx context.Context, r store.Reader) (found int, sound bool, err error) {
	data, err := r.Get(store.WithMaxBytes(ctx, int64(c.size)), chunkPrefix+c.name)
	var tooLarge *store.TooLargeError
	if errors.As(err, &tooLarge) {
		// An int has 32 bits on some platforms, and a wrapped length could be
		// c's own.
		return int(min(tooLarge.Size, math.MaxInt)), false, nil
	}
	if err != nil {
		return 0, false, err
	}
	return len(data), c.fits(len(data)) && sha256.Sum256(data) == c.sum, nil
}

// fits reports whether n is c's length.
//
// Spec: docs/adr/0051-what-a-bucket-says-is-checked-before-it-is-used.md §2
func (c wantedChunk) fits(n int) bool { return uint64(n) == uint64(c.size) }

// reportFaults counts and reports faults, with the files of ns that use each
// chunk. A chunk that ns does not name is neither counted nor reported, but put
// back: ns then took the place of a pruned snapshot, and only a snapshot still
// to come can need the chunk (ADR 0046 §4). If it is unchecked, it is also kept
// in unanswered, for checkBatch to judge.
func (v *bucketCheck) reportFaults(ns *namespace, faults []chunkFault) error {
	if len(faults) == 0 {
		return nil
	}
	chunks := make([]wantedChunk, 0, len(faults))
	for _, f := range faults {
		chunks = append(chunks, f.wantedChunk)
	}
	uses := ns.uses(chunks)
	for _, f := range faults {
		used := uses[f.name]
		if len(used) == 0 {
			v.putBack = append(v.putBack, f.wantedChunk)
			if f.kind == FindingUnchecked {
				v.unanswered = append(v.unanswered, f)
			}
			continue
		}
		finding := Finding{Kind: f.kind, Epoch: ns.epoch, Chunk: f.name, Size: f.size, Found: f.found, Err: f.err}
		switch f.kind {
		case FindingMissing:
			v.res.Missing++
		case FindingWrongSize:
			v.res.WrongSize++
		case FindingCorrupt:
			v.res.Corrupt++
		case FindingUnchecked:
			v.res.Unchecked++
			if err := v.report(finding); err != nil {
				return err
			}
			continue
		}
		for _, u := range used {
			finding.File = ns.path(u.inode)
			finding.Inode = u.inode
			finding.Offset = u.offset
			finding.Places = u.places
			if err := v.report(finding); err != nil {
				return err
			}
		}
	}
	return nil
}

// namespace is a decoded snapshot, with what a check looks up in it.
type namespace struct {
	key   string
	epoch uint64
	snap  *snapshot
	ids   []uint64 // of every inode, ascending, so that a run is repeatable

	// places says where a path from the root reaches each inode. It is nil
	// until a finding needs it, since most runs have none.
	places map[uint64]dirPlace
}

// dirPlace is one entry of a directory.
type dirPlace struct {
	dir  uint64
	name string
}

func newNamespace(key string, epoch uint64, snap *snapshot) *namespace {
	return &namespace{key: key, epoch: epoch, snap: snap, ids: slices.Sorted(maps.Keys(snap.Inodes))}
}

// chunkUse is one inode's use of a chunk.
type chunkUse struct {
	inode  uint64
	offset uint64 // of the first place, in bytes
	places int
}

// uses returns, by the chunk's name, which inodes use each of chunks, in
// ascending order.
func (ns *namespace) uses(chunks []wantedChunk) map[string][]chunkUse {
	uses := make(map[string][]chunkUse, len(chunks))
	for _, c := range chunks {
		uses[c.name] = nil
	}
	for _, id := range ns.ids {
		for i, c := range ns.snap.Inodes[id].Chunks {
			used, ok := uses[c.Hash]
			if !ok {
				continue
			}
			if last := len(used) - 1; last >= 0 && used[last].inode == id {
				used[last].places++
				continue
			}
			uses[c.Hash] = append(used, chunkUse{inode: id, offset: uint64(i) * uint64(ns.snap.ChunkSize), places: 1})
		}
	}
	return uses
}

// path returns a path from the root to the inode id, or "" if there is none.
func (ns *namespace) path(id uint64) string {
	if ns.places == nil {
		ns.findPlaces()
	}
	if id == rootInodeID {
		return "/"
	}
	var names []string
	for id != rootInodeID {
		p, ok := ns.places[id]
		if !ok {
			return ""
		}
		names = append(names, p.name)
		id = p.dir
	}
	slices.Reverse(names)
	return "/" + strings.Join(names, "/")
}

// findPlaces walks the directories from the root. Each inode keeps the first
// place it is found in, so the places form a tree, and following them upwards
// ends at the root even if the namespace has a loop.
func (ns *namespace) findPlaces() {
	ns.places = make(map[uint64]dirPlace)
	queue := []uint64{rootInodeID}
	for len(queue) > 0 {
		dir := queue[0]
		queue = queue[1:]
		n := ns.snap.Inodes[dir]
		if !n.isDir() {
			continue
		}
		for _, name := range slices.Sorted(maps.Keys(n.Entries)) {
			child := n.Entries[name]
			if _, ok := ns.snap.Inodes[child]; !ok || child == rootInodeID {
				continue
			}
			if _, ok := ns.places[child]; ok {
				continue
			}
			ns.places[child] = dirPlace{dir: dir, name: name}
			queue = append(queue, child)
		}
	}
}
