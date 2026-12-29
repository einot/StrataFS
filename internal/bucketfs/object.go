package bucketfs

// How a handle leads to an object, and how an object is made from a view and its stored
// record.
//
// Spec: docs/adr/0069-the-new-backend-answers-each-call-from-one-view-and-a-read-waits-while-the-store-is-away.md §2, §4

import (
	"context"
	"fmt"
	"math"

	"strata/internal/change"
	"strata/internal/dir"
	"strata/internal/inode"
	"strata/internal/policy"
	"strata/internal/tree"
	"strata/internal/vfs"
)

// handle is what a vfs.Handle names.
type handle struct {
	number     inode.Number
	generation uint64
}

// decodeHandle judges all of a handle that needs no view. So the number of its result is one
// that an object can have.
func decodeHandle(h vfs.Handle) (handle, error) {
	n, generation, ok := inode.DecodeHandle(h)
	if !ok {
		return handle{}, vfs.ErrBadHandle
	}
	if n == 0 || n > inode.MaxNumber {
		return handle{}, vfs.ErrStale
	}
	return handle{number: n, generation: generation}, nil
}

// object is an object at the moment of one view.
type object struct {
	number     inode.Number
	record     inode.Record // the newest attributes. Tree and Dir are the stored ones. They are zero for a new object, and in a step
	size, used uint64
	count      uint32 // the names in a directory
}

// policyObject is what a permission is judged by.
func (o *object) policyObject() policy.Object {
	return policy.Object{Type: o.record.Type, Mode: o.record.Mode, UID: o.record.UID, GID: o.record.GID}
}

// attr is what a client sees of an object.
func (f *FS) attr(o *object) vfs.Attr {
	return vfs.Attr{
		Type:   o.record.Type,
		Mode:   o.record.Mode,
		NLink:  o.record.NLink,
		UID:    o.record.UID,
		GID:    o.record.GID,
		Size:   o.size,
		Used:   o.used,
		FSID:   f.fsid,
		FileID: uint64(o.number),
		ATime:  inode.TimeOf(o.record.ATime),
		MTime:  inode.TimeOf(o.record.MTime),
		CTime:  inode.TimeOf(o.record.CTime),
	}
}

// objectOf puts the view v of n over raw, its record in v.Root. raw is not looked at if v
// says that the object is gone or new, and can then be nil. It fetches nothing. All rules
// about it are here, so that a listing and a GetAttr cannot differ.
func (f *FS) objectOf(n inode.Number, v change.ObjectView, raw *inode.Raw) (o object, isThere bool, err error) {
	if v.IsGone {
		return object{}, false, nil
	}
	var stored inode.Record
	if !v.IsNew {
		state, record, err := f.codec.Judge(n, raw)
		if err != nil {
			return object{}, false, err
		}
		if state != inode.StateUsed {
			if n == inode.Root {
				// The root directory exists as long as the filesystem, so this is damage and
				// no stale handle.
				return object{}, false, fmt.Errorf("inode record %d is free: %w", n, inode.ErrDamaged)
			}
			return object{}, false, nil
		}
		stored = record
	}

	o = object{number: n, record: stored}
	if v.HasRecord {
		o.record = v.Record
		o.record.Tree, o.record.Dir = stored.Tree, stored.Dir
	}
	if o.record.Type == vfs.TypeDir {
		o.size = addChange(stored.Dir.Size, v.Bytes)
		o.used = o.size
		o.count = uint32(min(addChange(uint64(stored.Dir.Count), v.Count), math.MaxUint32))
		return o, true, nil
	}
	o.size = stored.Tree.Size
	if v.HasSize {
		o.size = v.Size
	}
	// The sum is at most the size, and is never made where it could wrap.
	o.used = min(stored.Tree.Used, o.size)
	o.used += min(v.Added, o.size-o.used)
	return o, true, nil
}

// addChange is stored and change, or the nearest end of a uint64.
func addChange(stored uint64, change int64) uint64 {
	if change < 0 {
		// This is right for the least int64 too, which has no positive counterpart.
		return stored - min(stored, -uint64(change))
	}
	return stored + min(uint64(change), math.MaxUint64-stored)
}

// reader reads old blocks for one call that changes nothing, or for one look. Whoever makes
// it closes it.
type reader struct {
	fs      *FS
	blocks  *fetcher
	records *inode.File
	trees   *tree.Trees // of the data of files
	dirs    *dir.Dirs
}

// newReader makes a reader for the call of ctx. isBulk says which kind of permit its fetches
// ask for.
func (f *FS) newReader(ctx context.Context, isBulk bool) *reader {
	var permit *callPermit
	if f.takePermit != nil {
		permit = &callPermit{ctx: ctx, isBulk: isBulk, clock: f.clock, ask: f.takePermit, putBack: f.returnPermit}
	}
	blocks := f.newFetcher(permit)
	records, err := inode.NewFile(blocks, f.codec)
	mustMake("inode file", err)
	trees, err := tree.New(blocks, f.layout)
	mustMake("trees", err)
	dirs, err := dir.New(blocks, f.sealer)
	mustMake("directories", err)
	return &reader{fs: f, blocks: blocks, records: records, trees: trees, dirs: dirs}
}

// mustMake panics on an error of a constructor that newReader calls. They refuse only values
// that Open has used already, so an error is a fault in this package.
func mustMake(what string, err error) {
	if err != nil {
		panic(fmt.Sprintf("bucketfs: the %s of a reader cannot be made: %v", what, err))
	}
}

// close gives back the permit that this reader took. It is needed after an error too.
func (r *reader) close() {
	r.blocks.close()
}

// object returns object n of the view v. isThere is false if its record is free.
func (r *reader) object(ctx context.Context, n inode.Number, v change.ObjectView) (o object, isThere bool, err error) {
	var raw inode.Raw
	if !v.IsGone && !v.IsNew {
		if raw, err = r.records.Read(ctx, v.Root, n); err != nil {
			return object{}, false, err
		}
	}
	return r.fs.objectOf(n, v, &raw)
}

// resolve returns the object that h names in v, which is the view of its number. For an object
// that is gone, and for another one with the same number, it returns vfs.ErrStale.
func (r *reader) resolve(ctx context.Context, h handle, v change.ObjectView) (object, error) {
	o, isThere, err := r.object(ctx, h.number, v)
	if err != nil {
		return object{}, err
	}
	if !isThere || o.record.Generation != h.generation {
		return object{}, vfs.ErrStale
	}
	return o, nil
}
