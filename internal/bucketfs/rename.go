package bucketfs

// How an object gets another name. Up to four records change in one step, so no point can store
// a part of a rename.
//
// Spec: docs/adr/0069-the-new-backend-answers-each-call-from-one-view-and-a-read-waits-while-the-store-is-away.md §5, §6, §8;
// docs/adr/0066-a-directory-is-sorted-by-a-keyed-hash-and-cut-by-halving-so-equal-entries-give-an-equal-tree.md §7, §9

import (
	"context"

	"strata/internal/inode"
	"strata/internal/policy"
	"strata/internal/vfs"
)

// Rename gives the object that fromName names in fromDir the name toName in toDir, and takes
// that name from the object that has it.
//
// It has no look before Enter, since its policy needs the objects too.
func (f *FS) Rename(ctx context.Context, c vfs.Caller, fromDir vfs.Handle, fromName string, toDir vfs.Handle, toName string) error {
	if err := f.mayChange(ctx); err != nil {
		return err
	}
	if err := checkName(fromName); err != nil {
		return err
	}
	if err := checkNewName(toName); err != nil {
		return err
	}
	fromAt, err := decodeHandle(fromDir)
	if err != nil {
		return err
	}
	toAt, err := decodeHandle(toDir)
	if err != nil {
		return err
	}
	return f.apply(ctx, fromAt.number, f.namespaceCall(), func(s *stepRun) error {
		return s.rename(c, fromAt, fromName, toAt, toName)
	})
}

// rename is the step of Rename.
func (s *stepRun) rename(c vfs.Caller, fromAt handle, fromName string, toAt handle, toName string) error {
	source, err := s.resolve(fromAt)
	if err != nil {
		return err
	}
	target, err := s.resolve(toAt)
	if err != nil {
		return err
	}
	from, to := &source, &target
	if from.number == to.number {
		// With two values of one directory, saving the second would undo the first.
		to = from
	}
	if to.number == inode.Root && toName == snapshotName {
		return vfs.ErrInval
	}
	ask := policy.Request{Op: policy.OpRename, Caller: c, Object: from.policyObject(), Dst: to.policyObject()}
	if from.record.Type != vfs.TypeDir || to.record.Type != vfs.TypeDir {
		return refusalOfNoDirectory(ask)
	}

	oldEntry, isNamed, err := s.Lookup(from.number, fromName)
	if err != nil {
		return err
	}
	newEntry, isTaken, err := s.Lookup(to.number, toName)
	if err != nil {
		return err
	}
	isSame := isNamed && isTaken && oldEntry.Number == newEntry.Number
	isReplacing := isNamed && isTaken && !isSame
	var moved, replaced object
	if isNamed {
		if moved, err = s.objectOfEntry(from, oldEntry); err != nil {
			return err
		}
	}
	if isReplacing {
		if replaced, err = s.objectOfEntry(to, newEntry); err != nil {
			return err
		}
	}
	// A rename of an object onto itself takes no name out, so the sticky bit does not count (ADR
	// 0026 §2).
	if isNamed && !isSame {
		entry := moved.policyObject()
		ask.Entry = &entry
	}
	if isReplacing {
		entry := replaced.policyObject()
		ask.Replaced = &entry
	}
	if err := policy.Unix().Check(ask); err != nil {
		return err
	}
	if !isNamed {
		return vfs.ErrNoEnt
	}
	if isSame {
		return nil
	}

	isDir := moved.record.Type == vfs.TypeDir
	if isDir && from != to {
		if !s.hasMoveLock {
			return errMovesDirectory
		}
		isBelow, err := s.IsBelow(to.number, moved.number)
		if err != nil {
			return err
		}
		if isBelow {
			// The move would cut the directory off from the root.
			return vfs.ErrInval
		}
	}
	if isReplacing {
		isOverDir := replaced.record.Type == vfs.TypeDir
		switch {
		case isOverDir && !isDir:
			return vfs.ErrIsDir
		case !isOverDir && isDir:
			return vfs.ErrNotDir
		case isOverDir && replaced.count > 0:
			return vfs.ErrNotEmpty
		}
	}

	// The replaced object goes first, so that a directory at the highest count can still get
	// another one in the place of one that it has.
	isGone := false
	if isReplacing {
		if isGone, err = inode.Relink(&replaced.record, &to.record, nil); err != nil {
			return err
		}
	}
	if err := s.Unlink(from.number, fromName); err != nil {
		return err
	}
	if err := s.Link(to.number, toName, moved.number, moved.record.Type); err != nil {
		return err
	}
	if isGone {
		if err := s.Free(replaced.number, to.number); err != nil {
			return err
		}
	} else if isReplacing {
		replaced.record.CTime = s.now
		if err := s.save(&replaced); err != nil {
			return err
		}
	}
	if _, err := inode.Relink(&moved.record, &from.record, &to.record); err != nil {
		return err
	}
	if isDir {
		moved.record.Parent = to.number
	}
	// A create verifier stays: it belongs to the file and not to its name.
	moved.record.CTime = s.now
	if err := s.save(&moved); err != nil {
		return err
	}
	from.record.MTime, from.record.CTime = s.now, s.now
	to.record.MTime, to.record.CTime = s.now, s.now
	if from != to {
		if err := s.save(to); err != nil {
			return err
		}
	}
	return s.save(from)
}
