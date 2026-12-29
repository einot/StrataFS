package bucketfs

// What a client asks about one object, and what is the same for the whole mount.
//
// Spec: docs/adr/0069-the-new-backend-answers-each-call-from-one-view-and-a-read-waits-while-the-store-is-away.md §2, §3

import (
	"context"
	"slices"

	"strata/internal/policy"
	"strata/internal/vfs"
)

// Root is from memory. The caller gets a copy, since it could change the bytes.
func (f *FS) Root() vfs.Handle {
	return slices.Clone(f.root)
}

// MaxFileSize is that of the layout, which the filesystem has for good.
func (f *FS) MaxFileSize() uint64 {
	return f.layout.MaxSize()
}

// GetAttr returns the attributes that the object has in one view.
func (f *FS) GetAttr(ctx context.Context, h vfs.Handle) (vfs.Attr, error) {
	o, err := f.objectNow(ctx, h)
	if err != nil {
		return vfs.Attr{}, err
	}
	return f.attr(&o), nil
}

// Access asks the policy about the attributes of one view. The mount grants no change if it
// takes none.
func (f *FS) Access(ctx context.Context, c vfs.Caller, h vfs.Handle, want uint32) (uint32, error) {
	o, err := f.objectNow(ctx, h)
	if err != nil {
		return 0, err
	}
	return policy.AccessBits(policy.Unix(), c, o.policyObject(), want, f.points.Mutable()), nil
}

// objectNow returns the object that h names, from a view of its own. Its error is a bare
// vfs.Status.
func (f *FS) objectNow(ctx context.Context, h vfs.Handle) (object, error) {
	at, err := decodeHandle(h)
	if err != nil {
		return object{}, err
	}
	r := f.newReader(ctx, false)
	defer r.close()
	o, err := r.resolve(ctx, at, f.points.Sets().ViewObject(at.number))
	if err != nil {
		return object{}, f.judge(ctx, at.number, err)
	}
	return o, nil
}
