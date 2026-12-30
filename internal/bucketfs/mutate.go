package bucketfs

// How a call changes something. Each change of the filesystem goes through apply or applyThen,
// and a call that looks before Enter uses look or lookAtName. Such a look needs no room, so a
// call that is refused anyway does not wait behind a large copy.
//
// Spec: docs/adr/0069-the-new-backend-answers-each-call-from-one-view-and-a-read-waits-while-the-store-is-away.md §4, §5, §6

import (
	"context"
	"errors"
	"time"

	"strata/internal/change"
	"strata/internal/inode"
	"strata/internal/point"
	"strata/internal/policy"
	"strata/internal/vfs"
)

// lookTime is the clock of a look before Enter. Without it, a look on a slow store and the
// wait for a point after it could last longer than a client waits.
const lookTime = 30 * time.Second

// snapshotName is a name that the root directory keeps for the snapshots (ADR 0066 §7).
const snapshotName = ".snapshot"

// modeBits are the bits of a mode that a record keeps.
const modeBits uint32 = 0o7777

// errMovesDirectory is the result of a step that gives a directory another parent, and has no move lock.
var errMovesDirectory = errors.New("the step moves a directory to another parent")

// namespaceCall is the Call of a change of names or attributes. The client cannot send such a
// call again after its change, since the second one would find what the first one did.
func (f *FS) namespaceCall() point.Call {
	return point.Call{Waits: !f.asyncNamespace}
}

// mayChange is asked before the arguments of a call are judged, since a mount that takes no
// changes refuses a call whatever it asks for. Enter knows the right error. nil after it means
// that the mode has changed since. The error is a bare vfs.Status.
func (f *FS) mayChange(ctx context.Context) error {
	if f.points.Mutable() {
		return nil
	}
	pass, err := f.points.Enter(ctx, point.Call{})
	if err != nil {
		return point.StatusOf(err)
	}
	pass.End()
	return nil
}

// checkSize refuses a size that no file can have. size is nil if the call sets none.
func (f *FS) checkSize(size *uint64) error {
	if size != nil && *size > f.MaxFileSize() {
		return vfs.ErrFBig
	}
	return nil
}

// apply makes one change, and waits until it is durable if c says so. n is the object that the
// call asked about, for the log. A step that gives a size to another object says so in
// s.changes. The error is a bare vfs.Status.
//
// step can run many times, in the hold of a lock. These are its duties, and nothing checks
// them:
//
//   - It takes no lock, waits for nothing, and calls no method of Points or of Sets.
//   - It asks its policy once in each run, takes the time from s.now, and keeps no result of
//     an earlier run.
//   - It looks things up with the methods of stepRun, and not with those of s.Step. Else the
//     log can name another object than the one that is lost.
//   - If it gives a directory another parent and s.hasMoveLock is false, it returns
//     errMovesDirectory. It calls IsBelow only if s.hasMoveLock is true.
//   - After it, each directory but the root has a name in the directory that its Parent names.
//
// A call has one Pass at a time, so step does not lead to another apply.
func (f *FS) apply(ctx context.Context, n inode.Number, c point.Call, step func(s *stepRun) error) error {
	return f.applyThen(ctx, n, c, step, nil)
}

// applyThen is apply for a call that has something to do as soon as its change is made. If the
// wait for the point fails, the change stays all the same, and the error does not say so.
//
// changed can be nil. It is called once, in the goroutine of the caller, after the Pass has
// ended and before the wait. It is not called if the step has failed.
//
// TLA+: docs/tla/NfsDurability.tla OwnCommit, OwnCommitFails
func (f *FS) applyThen(ctx context.Context, n inode.Number, c point.Call, step func(s *stepRun) error, changed func()) error {
	ticket, about, err := f.enterAndStep(ctx, n, c, step)
	if err == nil && changed != nil {
		changed()
	}
	if err == nil && c.Waits {
		err = f.points.Wait(ctx, ticket)
	}
	if err == nil {
		return nil
	}
	status := point.StatusOf(err)
	var mismatch *mismatchError
	switch {
	case errors.Is(err, errMovesDirectory):
		f.logBrokenStep("bucketfs: the step asked for the move lock that it has")
		return vfs.ErrIO
	case status == vfs.OK:
		// The step has changed nothing, and the caller must not take this for a success.
		f.logBrokenStep("bucketfs: the step returned vfs.OK as an error")
		return vfs.ErrIO
	case errors.As(err, &mismatch):
		f.logMismatch(mismatch.directory, mismatch.number, mismatch.reason)
		return vfs.ErrIO
	case ctx.Err() == nil && status == vfs.ErrIO && reasonOf(err) != "":
		// internal/point has logged a fault of strata, and reasonOf has no word for one.
		f.logLost(about, err)
	}
	return status
}

// logBrokenStep logs a fault of a step that internal/point cannot know as one.
func (f *FS) logBrokenStep(fault string) {
	f.log.Error("a step broke a contract inside strata and changed nothing", "err", fault)
}

// enterAndStep is the part of applyThen that has a Pass. The Pass has ended when it returns, also
// after a panic of step: a wait for a point must not keep room from other calls.
//
// about is the object that the log names if a block is lost: that of the last look-up of the
// last run. If that run returned nil, only the judgement after it needs the block. Then about
// is the object that the call changes: n, unless the step has named another one in changes.
// All runs are in the goroutine of the caller, so about needs no lock.
//
// TLA+: docs/tla/NfsDurability.tla Apply
func (f *FS) enterAndStep(ctx context.Context, n inode.Number, c point.Call, step func(s *stepRun) error) (ticket point.Ticket, about inode.Number, err error) {
	about = n
	pass, err := f.points.Enter(ctx, c)
	if err != nil {
		return point.Ticket{}, about, err
	}
	defer pass.End()
	// hasMoveLock is a constant of each Step and no note of an earlier run: a run that lacked a
	// block does not come back here.
	run := func(hasMoveLock bool) func(*change.Step) error {
		return func(s *change.Step) error {
			r := &stepRun{Step: s, fs: f, hasMoveLock: hasMoveLock, now: inode.NanosOf(f.clock.Now()), about: n, changes: n}
			err := step(r)
			about = r.changes
			if err != nil {
				about = r.about
			}
			return err
		}
	}
	ticket, err = pass.Step(run(false))
	if errors.Is(err, errMovesDirectory) {
		pass.LockMoves()
		ticket, err = pass.Step(run(true))
	}
	return ticket, about, err
}

// look runs what a call reads before Enter, with a clock and a reader of its own. nil means
// that the call goes on to Enter. Else the error is a bare vfs.Status. n is the object that the
// call asked about.
//
// The permit of the look is back when it returns. Else Enter would keep that one, and an
// UNSTABLE WRITE could count as no bulk call.
func (f *FS) look(ctx context.Context, n inode.Number, isBulk bool, run func(ctx context.Context, r *reader) error) error {
	timed, stop := until(ctx, f.clock.After(lookTime))
	// After the judgement: stop ends timed, and every error would then look like that of a call
	// that has ended.
	defer stop()
	return f.judge(timed, n, f.runLook(timed, isBulk, run))
}

// runLook gives run a reader, and closes it also after a panic.
func (f *FS) runLook(ctx context.Context, isBulk bool, run func(ctx context.Context, r *reader) error) error {
	r := f.newReader(ctx, isBulk)
	defer r.close()
	return run(ctx, r)
}

// lookAtName is the look of a call that adds a name to the directory h or takes one out of it.
// op is policy.OpAddEntry or policy.OpRemoveEntry.
//
// It is no Lookup: it asks another permission, and never reads the record that the entry
// names. So a name whose record is lost still gives vfs.ErrExist to a creation. The step asks
// everything again, and only its answer counts.
func (f *FS) lookAtName(ctx context.Context, c vfs.Caller, h vfs.Handle, name string, op policy.Op) error {
	at, err := decodeHandle(h)
	if err != nil {
		return err
	}
	isCreation := op == policy.OpAddEntry
	return f.look(ctx, at.number, false, func(ctx context.Context, r *reader) error {
		v, _ := f.points.Sets().ViewName(at.number, name, nil)
		d, err := r.resolve(ctx, at, v.ObjectView)
		if err != nil {
			return err
		}
		if isCreation && d.number == inode.Root && name == snapshotName {
			return vfs.ErrInval
		}
		// A removal has no Entry here, so the sticky bit is judged by the step alone.
		if err := policy.Unix().Check(policy.Request{Op: op, Caller: c, Object: d.policyObject()}); err != nil {
			return err
		}
		_, isThere, err := r.entry(ctx, &d, &v, name, &storedNames{})
		switch {
		case err != nil:
			return err
		case isCreation && isThere:
			return vfs.ErrExist
		case !isCreation && !isThere:
			return vfs.ErrNoEnt
		}
		return nil
	})
}
