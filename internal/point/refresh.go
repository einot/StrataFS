package point

// What a mount does about fsinfo while no point runs: the idle Refresh, the end of a doubt
// that it began, and the view of a read-only mount.
//
// Spec: docs/adr/0068-a-call-that-must-be-durable-waits-for-a-consistency-point-that-it-shares.md §5, §9, §10, §13, §15; docs/adr/0067-a-filesystem-has-a-level-that-only-rises-and-strata-create-writes-fsinfo-last.md §7, §9

import (
	"context"
	"errors"

	"strata/internal/inode"
	"strata/internal/volume"
)

// noOutcome is what a try gives that has no point and found nothing against the mount.
const noOutcome outcome = 0

// startRefresh starts the Refresh that is due. If a point or a doubt has the store, or a
// stop has begun, it leaves it out and asks for the next one.
func (d *driver) startRefresh() {
	p := d.points
	if d.results != nil || d.isPausing || d.stopCtx != nil || p.phaseNow() != phaseIdle {
		d.askForRefresh()
		return
	}
	if p.mode.State() == mountReadOnly {
		var next inode.FileRecord // the try writes it before its result is there
		d.start(func(ctx context.Context) (outcome, error) {
			root, err := p.readView(ctx)
			next = root
			return noOutcome, err
		}, func(r tryResult) { d.afterView(r, next) })
	} else {
		d.start(p.refresh, d.afterRefresh)
	}
	d.isRefreshing = true
}

// askForRefresh begins the time to the next Refresh.
func (d *driver) askForRefresh() {
	if !d.points.isOver() {
		d.refreshTimer = d.points.clock.After(refreshTime)
	}
}

// refresh is the try of a writable mount. Its view does not move, also if Durable did
// (§9). Any error but the two says nothing against the mount: it still knows what is
// durable, and internal/volume has logged the read.
//
// TLA+: docs/tla/ConsistencyPoint.tla IdleDoubt, Settle
func (p *Points) refresh(ctx context.Context) (outcome, error) {
	_, err := p.store.Refresh(ctx)
	switch {
	case errors.Is(err, volume.ErrDiverged):
		return outcomeDiverged, err
	case errors.Is(err, volume.ErrInDoubt):
		return outcomeInDoubt, err
	}
	return noOutcome, err
}

// afterRefresh asks for the next Refresh before the pause of a doubt begins (§13).
//
// TLA+: docs/tla/ConsistencyPoint.tla IdleDoubt, Settle
func (d *driver) afterRefresh(r tryResult) {
	p := d.points
	switch r.outcome {
	case noOutcome:
		d.askForRefresh()
	case outcomeInDoubt:
		if !p.firePhase(phaseIdleDoubt) {
			return
		}
		p.fireHealth(healthDoubtBegan)
		d.askForRefresh()
		d.noteFailure(r, "") // internal/volume has logged the read
	default:
		p.endMount(r.err)
	}
}

// startSettle starts the try that can end a doubt without a sealed set.
//
// TLA+: docs/tla/ConsistencyPoint.tla Settle
func (d *driver) startSettle() {
	p := d.points
	d.start(func(ctx context.Context) (outcome, error) {
		if err := p.store.Settle(ctx); err != nil {
			return outcomeOfSettle(err), err
		}
		return noOutcome, nil
	}, d.afterDoubt)
}

// afterDoubt follows a try of startSettle. If changes are left, the health stays Failing,
// and that alone makes the next point due.
//
// TLA+: docs/tla/ConsistencyPoint.tla Settle
func (d *driver) afterDoubt(r tryResult) {
	p := d.points
	switch r.outcome {
	case noOutcome:
		if !p.firePhase(phaseDoubtOver) {
			return
		}
		d.lastErr = nil
		if live, sealed := p.sets.Counts(); live+sealed == 0 {
			p.fireHealth(healthDoubtCleared)
			d.failures = 0
		}
	case outcomeInDoubt:
		d.noteFailure(r, "") // internal/volume has logged the read
	default:
		p.endMount(r.err)
	}
}

// servedRoot is the root that every view has now.
func (p *Points) servedRoot() inode.FileRecord {
	return p.sets.ViewObject(inode.Root).Root
}

// readView is the try of a read-only mount. It returns the root to serve from now on, whose
// root directory it has read if the mount does not serve it yet.
//
// What Refresh returned does not count: it reports a new root only once, and a root whose
// directory could not be read then has to be tried again. Its error is in the log of
// internal/volume.
func (p *Points) readView(ctx context.Context) (inode.FileRecord, error) {
	_, _ = p.store.Refresh(ctx)
	root, _ := p.store.Durable()
	if root == p.servedRoot() {
		return root, nil
	}
	codec, err := inode.NewCodec(p.layout)
	if err != nil {
		return inode.FileRecord{}, err
	}
	file, err := inode.NewFile(p.blocks, codec)
	if err != nil {
		return inode.FileRecord{}, err
	}
	if _, err := volume.RootDirectory(ctx, file, codec, root); err != nil {
		return inode.FileRecord{}, err
	}
	return root, nil
}

// afterView moves the view to next, if the try gave no error. After one the view stays, and
// nothing ends, also after a panic (§13). A cut Refresh whose RootDirectory still succeeds
// moves the view.
func (d *driver) afterView(r tryResult, next inode.FileRecord) {
	p := d.points
	err := r.err
	if err == nil && next != p.servedRoot() {
		err = p.sets.Move(next)
	}
	// A read that Stop cut off is no news. A panic is, whenever it came.
	if err != nil && (!r.isCut || r.outcome == outcomeFault) {
		p.log.Error("the root directory of a newer fsinfo cannot be read; the mount keeps its view", "err", err)
	}
	d.askForRefresh()
}
