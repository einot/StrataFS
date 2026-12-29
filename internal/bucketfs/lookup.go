package bucketfs

// How a name leads to an object. The directory and the object have to come from one hold of
// the gate, but the number of the object is only known after a fetch. So a look-up goes in
// turns, and answers from the last one alone.
//
// Spec: docs/adr/0069-the-new-backend-answers-each-call-from-one-view-and-a-read-waits-while-the-store-is-away.md §2, §3, §5

import (
	"context"

	"strata/internal/change"
	"strata/internal/dir"
	"strata/internal/inode"
	"strata/internal/policy"
	"strata/internal/vfs"
)

// Lookup finds a name in a directory. "." is the directory itself, and ".." the one that its
// record names as its parent.
func (f *FS) Lookup(ctx context.Context, c vfs.Caller, dir vfs.Handle, name string) (vfs.Handle, vfs.Attr, error) {
	at, err := decodeHandle(dir)
	if err != nil {
		return nil, vfs.Attr{}, err
	}
	r := f.newReader(ctx, false)
	defer r.close()

	var want []inode.Number // what the turn before asked for
	var kept storedNames
	// There is no limit on the turns. Another one comes only if another call changed the name,
	// or if a point was stored in between.
	for {
		if ctx.Err() != nil {
			return nil, vfs.Attr{}, vfs.ErrJukebox
		}
		v, others := f.points.Sets().ViewName(at.number, name, want)
		d, err := r.resolve(ctx, at, v.ObjectView)
		if err == nil {
			err = policy.Unix().Check(policy.Request{Op: policy.OpLookup, Caller: c, Object: d.policyObject()})
		}
		if err != nil {
			return nil, vfs.Attr{}, f.judge(ctx, at.number, err)
		}
		// The root directory has nothing above it.
		if name == "." || name == ".." && d.number == inode.Root {
			return f.found(&d)
		}
		e, err := r.target(ctx, &d, &v, name, &kept)
		if err != nil {
			return nil, vfs.Attr{}, f.judge(ctx, at.number, err)
		}
		number := inode.Number(e.Number)
		if len(want) == 0 || want[0] != number {
			// An object of another turn could be one that has the number since then.
			want = []inode.Number{number}
			continue
		}
		o, isThere, err := r.object(ctx, number, others[0])
		if err != nil {
			return nil, vfs.Attr{}, f.judge(ctx, number, err)
		}
		if err := f.compare(&d, e, &o, isThere, name == ".."); err != nil {
			return nil, vfs.Attr{}, err
		}
		return f.found(&o)
	}
}

// found is the answer of a look-up.
func (f *FS) found(o *object) (vfs.Handle, vfs.Attr, error) {
	return inode.EncodeHandle(o.number, o.record.Generation), f.attr(o), nil
}

// target returns the entry of a name in directory d, or vfs.ErrNoEnt. No directory stores an
// entry for "..", so the one for that is made from the record of d.
func (r *reader) target(ctx context.Context, d *object, v *change.DirView, name string, kept *storedNames) (dir.Entry, error) {
	if name == ".." {
		return dir.Entry{Number: uint64(d.record.Parent), Type: vfs.TypeDir, Name: name}, nil
	}
	e, isThere, err := r.entry(ctx, d, v, name, kept)
	if err != nil {
		return dir.Entry{}, err
	}
	if !isThere {
		return dir.Entry{}, vfs.ErrNoEnt
	}
	return e, nil
}

// compare says whether o is what entry e of directory d names, by the table of ADR 0066 §9.
// Both come from one hold of the gate, so a difference is damage and no change of another
// call. It logs that, and returns vfs.ErrIO. isParent says that e is the one for "..".
func (f *FS) compare(d *object, e dir.Entry, o *object, isThere, isParent bool) error {
	reason := mismatchOf(d, e, o, isThere, isParent)
	if reason == "" {
		return nil
	}
	n := inode.Number(e.Number)
	if reason == "free" && !isParent {
		// A new object with this number would appear under the old name too.
		f.points.Sets().Avoid(n)
	}
	f.logMismatch(d.number, n, reason)
	return vfs.ErrIO
}

// mismatchOf is the judgement of compare, and does nothing else. It returns free, type or
// parent, or "" if o is what e names.
func mismatchOf(d *object, e dir.Entry, o *object, isThere, isParent bool) string {
	switch {
	case !isThere:
		return "free"
	case o.record.Type != e.Type:
		return "type"
	case !isParent && o.record.Type == vfs.TypeDir && o.record.Parent != d.number:
		return "parent"
	}
	return ""
}
