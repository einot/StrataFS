package bucketfs

// How the attributes of an object change. One step applies all of them or none.
//
// Spec: docs/adr/0069-the-new-backend-answers-each-call-from-one-view-and-a-read-waits-while-the-store-is-away.md §6, §7

import (
	"context"

	"strata/internal/inode"
	"strata/internal/policy"
	"strata/internal/vfs"
)

// SetAttr changes the attributes that sa sets, and returns those that the object has after
// that. A call that sets nothing waits as any other: what it answers must not be lost in a
// crash either.
func (f *FS) SetAttr(ctx context.Context, c vfs.Caller, h vfs.Handle, sa vfs.SetAttr) (vfs.Attr, error) {
	if err := f.mayChange(ctx); err != nil {
		return vfs.Attr{}, err
	}
	if !isTimeHow(sa.ATime.How) || !isTimeHow(sa.MTime.How) {
		return vfs.Attr{}, vfs.ErrInval
	}
	if err := f.checkSize(sa.Size); err != nil {
		return vfs.Attr{}, err
	}
	at, err := decodeHandle(h)
	if err != nil {
		return vfs.Attr{}, err
	}

	var attr vfs.Attr
	err = f.apply(ctx, at.number, f.namespaceCall(), func(s *stepRun) error {
		o, err := s.resolve(at)
		if err != nil {
			return err
		}
		if err := judgeSetAttr(c, &o, &sa); err != nil {
			return err
		}
		// After every other refusal, as the contract asks.
		if sa.Guard != nil && !inode.TimeOf(o.record.CTime).Equal(*sa.Guard) {
			return vfs.ErrNotSync
		}
		if !setsSomething(&sa) {
			attr = f.attr(&o)
			return nil
		}
		o, err = s.setAttributes(o, &sa)
		if err != nil {
			return err
		}
		attr = f.attr(&o)
		return nil
	})
	if err != nil {
		return vfs.Attr{}, err
	}
	return attr, nil
}

// setAttributes gives o what sa sets, which is at least one attribute, and returns o as it is
// after that. It asks no policy and compares no guard: its caller has done both. SetAttr uses
// it, and a Create that gives a size to a file that is there (ADR 0077 §1).
func (s *stepRun) setAttributes(o object, sa *vfs.SetAttr) (object, error) {
	// Resize only notes a cut. The old chunk is asked for after the run, and a Create has asked
	// about the directory.
	s.changes = o.number
	if sa.Size != nil {
		if err := s.Resize(o.number, *sa.Size); err != nil {
			return object{}, err
		}
	}
	changeRecord(&o.record, sa, s.now)
	if err := s.save(&o); err != nil {
		return object{}, err
	}
	// o does not follow Resize, so the new size and used come from another look-up.
	o, isThere, err := s.find(o.number)
	if err != nil {
		return object{}, err
	}
	if !isThere {
		return object{}, vfs.ErrStale
	}
	return o, nil
}

// isTimeHow says whether how is one of the three values of the contract.
func isTimeHow(how vfs.TimeHow) bool {
	switch how {
	case vfs.DontChange, vfs.SetToServerTime, vfs.SetToClientTime:
		return true
	}
	return false
}

// setsTimes says whether sa sets at least one time.
func setsTimes(sa *vfs.SetAttr) bool {
	return sa.ATime.How != vfs.DontChange || sa.MTime.How != vfs.DontChange
}

// setsSomething says whether sa sets at least one attribute. A guard is none.
func setsSomething(sa *vfs.SetAttr) bool {
	return sa.Size != nil || sa.Mode != nil || sa.UID != nil || sa.GID != nil || setsTimes(sa)
}

// judgeSetAttr asks the policy about each attribute that sa sets, and returns the first
// refusal. Each question is about o as it was before the call, so that no part of a call can
// give the caller the right to another part. The order is that of ADR 0024 §2 and ADR 0031 §4.
func judgeSetAttr(c vfs.Caller, o *object, sa *vfs.SetAttr) error {
	var asks []policy.Request
	if sa.Size != nil {
		asks = append(asks, policy.Request{Op: policy.OpTruncate})
	}
	if sa.Mode != nil {
		asks = append(asks, policy.Request{Op: policy.OpChmod})
	}
	if sa.UID != nil {
		asks = append(asks, policy.Request{Op: policy.OpChown, UID: *sa.UID})
	}
	if sa.GID != nil {
		asks = append(asks, policy.Request{Op: policy.OpChgrp, GID: *sa.GID})
	}
	if setsTimes(sa) {
		isTouch := sa.ATime.How == vfs.SetToServerTime && sa.MTime.How == vfs.SetToServerTime
		asks = append(asks, policy.Request{Op: policy.OpSetTimes, Touch: isTouch})
	}
	for _, ask := range asks {
		ask.Caller, ask.Object = c, o.policyObject()
		if err := policy.Unix().Check(ask); err != nil {
			return err
		}
	}
	return nil
}

// changeRecord puts what sa sets into r, but for the size, which is not in r. sa sets at least
// one attribute. now is the time of the step.
func changeRecord(r *inode.Record, sa *vfs.SetAttr, now int64) {
	if sa.Size != nil {
		r.MTime = now // before the times, since one that the call sets wins
	}
	if sa.Mode != nil {
		// The word is that of the client, and a record takes no other bits.
		r.Mode = *sa.Mode & modeBits
	}
	if sa.UID != nil {
		r.UID = *sa.UID
	}
	if sa.GID != nil {
		r.GID = *sa.GID
	}
	r.ATime = newTime(sa.ATime, r.ATime, now)
	r.MTime = newTime(sa.MTime, r.MTime, now)
	r.CTime = now
	r.ClearVerifier()
}

// newTime is what set makes of the time old.
func newTime(set vfs.SetTime, old, now int64) int64 {
	switch set.How {
	case vfs.SetToServerTime:
		return now
	case vfs.SetToClientTime:
		return inode.NanosOf(set.Time)
	}
	return old
}
