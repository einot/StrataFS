package inode

import (
	"math"

	"strata/internal/vfs"
)

// leastDirLinks is the count of a directory without a directory in it: its name,
// and its own ".".
const leastDirLinks = 2

// Relink makes every change of a link count (ADR 0065 §8). It adds a name of r to
// the directory to, removes one from the directory from, or moves one. from is
// nil for a new name, and to is nil for a removed one. The same pointer twice
// means one directory. gone reports that r has no name left.
//
// It returns ErrTooMany for a count that would pass 2^32-1. It returns ErrInvalid
// if r is nil, if from and to are both nil, if one of them is no directory or is
// r, if r has a type that no record has, for a removal or a move at count 0, and
// for a new name of a directory whose count is not 0. On an error it changes
// nothing.
func Relink(r, from, to *Record) (gone bool, err error) {
	if r == nil || from == nil && to == nil || r == from || r == to {
		return false, ErrInvalid
	}
	if from != nil && from.Type != vfs.TypeDir || to != nil && to.Type != vfs.TypeDir {
		return false, ErrInvalid
	}
	isDir := r.Type == vfs.TypeDir
	if !isDir && r.Type != vfs.TypeReg && r.Type != vfs.TypeLnk {
		return false, ErrInvalid
	}
	// What has a name has a count, and a directory has only one name.
	if from != nil && r.NLink == 0 || from == nil && isDir && r.NLink != 0 {
		return false, ErrInvalid
	}
	if from == to {
		return false, nil
	}

	// Only the count that goes up can be refused, so that is asked before
	// anything changes.
	grows := to
	if !isDir {
		grows = nil
		if from == nil {
			grows = r
		}
	}
	if grows != nil && grows.NLink == math.MaxUint32 {
		return false, ErrTooMany
	}

	switch {
	case !isDir && from == nil:
		r.NLink++
	case !isDir && to == nil:
		r.NLink--
	case isDir && from == nil:
		r.NLink = leastDirLinks
	case isDir && to == nil:
		r.NLink = 0
	}
	if isDir {
		// A count that is already too low was wrong before. It stays as it is, and
		// verify finds it.
		if from != nil && from.NLink > leastDirLinks {
			from.NLink--
		}
		if to != nil {
			to.NLink++
		}
	}
	return to == nil && r.NLink == 0, nil
}
