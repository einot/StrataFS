package bucketfs

// How a name is taken out of a directory. That goes for a name whose object is gone too: such
// an entry is damage, and without a way to remove it the directory could never be removed.
//
// Spec: docs/adr/0069-the-new-backend-answers-each-call-from-one-view-and-a-read-waits-while-the-store-is-away.md §5, §6, §8;
// docs/adr/0066-a-directory-is-sorted-by-a-keyed-hash-and-cut-by-halving-so-equal-entries-give-an-equal-tree.md §7, §9

import (
	"context"

	"strata/internal/inode"
	"strata/internal/policy"
	"strata/internal/vfs"
)

// Remove takes out the name of an object that is no directory.
func (f *FS) Remove(ctx context.Context, c vfs.Caller, dir vfs.Handle, name string) error {
	return f.removeName(ctx, c, dir, name, false)
}

// Rmdir removes an empty directory.
func (f *FS) Rmdir(ctx context.Context, c vfs.Caller, dir vfs.Handle, name string) error {
	return f.removeName(ctx, c, dir, name, true)
}

// removeName is Remove, and with wantDir Rmdir.
func (f *FS) removeName(ctx context.Context, c vfs.Caller, dir vfs.Handle, name string, wantDir bool) error {
	if err := f.mayChange(ctx); err != nil {
		return err
	}
	if err := checkName(name); err != nil {
		return err
	}
	at, err := decodeHandle(dir)
	if err != nil {
		return err
	}
	if err := f.lookAtName(ctx, c, dir, name, policy.OpRemoveEntry); err != nil {
		return err
	}
	var lost inode.Number // what the name led to if that has no object, else 0
	step := func(s *stepRun) error {
		var err error
		lost, err = s.takeOut(c, at, name, wantDir)
		return err
	}
	// The line is not written in the step, which can run many times, and can fail after it has set
	// lost. Nor does it wait for the point: if that wait fails, the name is gone all the same.
	return f.applyThen(ctx, at.number, f.namespaceCall(), step, func() {
		if lost != 0 {
			f.log.Warn("a name without an object was removed", "directory", uint64(at.number), "inode", uint64(lost))
		}
	})
}

// takeOut is the step of removeName. lost is the number in the entry if its record is free,
// else 0.
func (s *stepRun) takeOut(c vfs.Caller, at handle, name string, wantDir bool) (lost inode.Number, err error) {
	d, err := s.resolve(at)
	if err != nil {
		return 0, err
	}
	ask := policy.Request{Op: policy.OpRemoveEntry, Caller: c, Object: d.policyObject()}
	if d.record.Type != vfs.TypeDir {
		return 0, refusalOfNoDirectory(ask)
	}
	e, isNamed, err := s.Lookup(d.number, name)
	if err != nil {
		return 0, err
	}
	number := inode.Number(e.Number)
	var o object
	var isThere bool
	if isNamed {
		if o, isThere, err = s.find(number); err != nil {
			return 0, err
		}
		// Nobody owns an object that is gone, so the sticky bit is judged as if the owner of the
		// directory did.
		entry := policy.Object{UID: d.record.UID}
		if isThere {
			if err := s.match(&d, e, &o, isThere); err != nil {
				return 0, err
			}
			entry = o.policyObject()
		}
		ask.Entry = &entry
	}
	if err := policy.Unix().Check(ask); err != nil {
		return 0, err
	}
	// The type in the entry is that of the object, or the only one that is left.
	isDir := e.Type == vfs.TypeDir
	switch {
	case !isNamed:
		return 0, vfs.ErrNoEnt
	case isDir && !wantDir:
		return 0, vfs.ErrIsDir
	case !isDir && wantDir:
		return 0, vfs.ErrNotDir
	case isDir && o.count > 0:
		return 0, vfs.ErrNotEmpty
	}

	if !isThere {
		// This stands in for the object with its last name, so that Relink also makes this change
		// of the count of d. It is never saved.
		o.record = inode.Record{Type: e.Type, NLink: 1}
		lost = number
	}
	isGone, err := inode.Relink(&o.record, &d.record, nil)
	if err != nil {
		return 0, err
	}
	if err := s.Unlink(d.number, name); err != nil {
		return 0, err
	}
	switch {
	case !isThere:
		// The record is free already.
	case isGone:
		err = s.Free(o.number, d.number)
	default:
		o.record.CTime = s.now
		err = s.save(&o)
	}
	if err != nil {
		return 0, err
	}
	d.record.MTime, d.record.CTime = s.now, s.now
	return lost, s.save(&d)
}

// refusalOfNoDirectory asks the policy about a call on a handle that is no directory. No name
// can be looked for there, so the call must end here, whatever the policy says.
func refusalOfNoDirectory(ask policy.Request) error {
	if err := policy.Unix().Check(ask); err != nil {
		return err
	}
	return vfs.ErrNotDir
}
