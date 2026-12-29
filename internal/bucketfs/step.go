package bucketfs

// What the function of a step gets from apply: the step itself, one reading of the clock, and
// look-ups that note which object they are about. A missing block does not say whose it is, so
// without that note the log would name the object that the call asked about, which can be a
// sound directory.
//
// Spec: docs/adr/0069-the-new-backend-answers-each-call-from-one-view-and-a-read-waits-while-the-store-is-away.md §5, §6, §8

import (
	"fmt"

	"strata/internal/change"
	"strata/internal/dir"
	"strata/internal/inode"
	"strata/internal/vfs"
)

// stepRun is one run of the function of apply. It is good only during that run.
type stepRun struct {
	*change.Step
	fs          *FS
	hasMoveLock bool
	now         int64        // the one reading of the clock in this run, as a record has it
	about       inode.Number // the object of the last look-up, for the log
	changes     inode.Number // the object that the call changes, for the log if the judgement after the run lacks a block
}

// Object is that of change.Step, and notes n.
func (s *stepRun) Object(n inode.Number) (change.Object, bool, error) {
	s.about = n
	return s.Step.Object(n)
}

// Lookup is that of change.Step, and notes the directory.
func (s *stepRun) Lookup(d inode.Number, name string) (dir.Entry, bool, error) {
	s.about = d
	return s.Step.Lookup(d, name)
}

// IsBelow is that of change.Step, and notes d, where the walk begins.
func (s *stepRun) IsBelow(d, top inode.Number) (bool, error) {
	s.about = d
	return s.Step.IsBelow(d, top)
}

// find is Object as an object of this package. isThere is false if the record of n is free.
func (s *stepRun) find(n inode.Number) (o object, isThere bool, err error) {
	found, isThere, err := s.Object(n)
	if err != nil {
		return object{}, false, err
	}
	if !isThere {
		if n == inode.Root {
			// As in objectOf: the root directory exists as long as the filesystem.
			return object{}, false, fmt.Errorf("inode record %d is free: %w", n, inode.ErrDamaged)
		}
		return object{}, false, nil
	}
	return object{number: n, record: found.Record, size: found.Size, used: found.Used, count: found.Count}, true, nil
}

// resolve returns the object that a handle names in this run. For an object that is gone, and
// for another one with the same number, it returns vfs.ErrStale. It asks no policy.
func (s *stepRun) resolve(at handle) (object, error) {
	o, isThere, err := s.find(at.number)
	if err != nil {
		return object{}, err
	}
	if !isThere || o.record.Generation != at.generation {
		return object{}, vfs.ErrStale
	}
	return o, nil
}

// match returns nil if o is what entry e of directory d names, and else a *mismatchError.
//
// It must not call compare: Avoid takes the gate of the sets, and a run holds that. If a change
// of another call waits for the gate at that moment, both would wait for ever. For a free
// record, change.Step.Object has done what Avoid does. The line is for apply to log, since
// this can run many times.
func (s *stepRun) match(d *object, e dir.Entry, o *object, isThere bool) error {
	if reason := mismatchOf(d, e, o, isThere, false); reason != "" {
		return &mismatchError{directory: d.number, number: inode.Number(e.Number), reason: reason}
	}
	return nil
}

// save gives the changed record of o the counter of this step, and makes it the newest one.
func (s *stepRun) save(o *object) error {
	o.record.Change = s.Counter()
	return s.SetRecord(o.number, o.record)
}

// mismatchError says that an entry does not fit its object, by the table of ADR 0066 §9.
type mismatchError struct {
	directory, number inode.Number
	reason            string // free, type or parent
}

// Error has no name of a file, since the text can go into the log.
func (e *mismatchError) Error() string {
	return fmt.Sprintf("an entry of directory %d does not match inode %d: %s", e.directory, e.number, e.reason)
}

// Unwrap returns the status that the call gets.
func (e *mismatchError) Unwrap() error {
	return vfs.ErrIO
}
