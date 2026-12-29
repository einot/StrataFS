package bucketfs

// The bytes of a file and the target of a symlink. Neither call has a clock: a slow fetch
// that goes on is not cut, since a large read on a slow link would then never end.
//
// Spec: docs/adr/0069-the-new-backend-answers-each-call-from-one-view-and-a-read-waits-while-the-store-is-away.md §2, §3, §4

import (
	"context"
	"math"

	"strata/internal/change"
	"strata/internal/policy"
	"strata/internal/tree"
	"strata/internal/vfs"
)

// Read returns the bytes that a range of the file has in one view.
//
// TLA+: docs/tla/TreeData.tla UseView
func (f *FS) Read(ctx context.Context, c vfs.Caller, h vfs.Handle, off uint64, count uint32) (data []byte, eof bool, err error) {
	at, err := decodeHandle(h)
	if err != nil {
		return nil, false, err
	}
	end := off + uint64(count)
	if end < off {
		end = math.MaxUint64
	}
	r := f.newReader(ctx, true)
	defer r.close()
	v := f.points.Sets().ViewFile(at.number, off, end)
	o, err := r.resolve(ctx, at, v.ObjectView)
	if err == nil {
		err = policy.Unix().Check(policy.Request{Op: policy.OpRead, Caller: c, Object: o.policyObject()})
	}
	if err == nil {
		data, err = r.content(ctx, &o, &v, off, end)
	}
	if err != nil {
		return nil, false, f.judge(ctx, at.number, err)
	}
	return data, end >= o.size, nil
}

// ReadLink returns the target of a symlink. It asks no policy: whoever has found the link may
// read it (ADR 0029).
func (f *FS) ReadLink(ctx context.Context, h vfs.Handle) (string, error) {
	at, err := decodeHandle(h)
	if err != nil {
		return "", err
	}
	r := f.newReader(ctx, false)
	defer r.close()
	v := f.points.Sets().ViewFile(at.number, 0, vfs.MaxSymlinkTarget)
	o, err := r.resolve(ctx, at, v.ObjectView)
	if err == nil && o.record.Type != vfs.TypeLnk {
		err = vfs.ErrInval
	}
	var target []byte
	if err == nil {
		// No record of a longer target is sound, so this is all of it.
		target, err = r.content(ctx, &o, &v, 0, vfs.MaxSymlinkTarget)
	}
	if err != nil {
		return "", f.judge(ctx, at.number, err)
	}
	return string(target), nil
}

// content returns the bytes of o from off to end, or to its size. v is the view of this range
// that o was made from.
func (r *reader) content(ctx context.Context, o *object, v *change.FileView, off, end uint64) ([]byte, error) {
	end = min(end, o.size)
	if off >= end {
		return nil, nil
	}
	// What neither a Part nor the stored tree has stays zero.
	data := make([]byte, end-off)

	// The stored tree counts only below oldEnd. For a new object it is empty.
	oldEnd := min(v.Keep, o.record.Tree.Size, end)
	var gaps []tree.Part
	at := off // the end of what is done
	addGap := func(to uint64) {
		if to = min(to, oldEnd); at < to {
			gap := data[at-off : to-off]
			gaps = append(gaps, tree.Part{Off: at, P: gap})
		}
	}
	for _, p := range v.Parts {
		from, to := max(p.Off, off), min(p.Off+uint64(len(p.P)), end)
		if from >= to {
			continue
		}
		piece := p.P[from-p.Off : to-p.Off]
		copy(data[from-off:], piece)
		addGap(from)
		at = to
	}
	addGap(end)
	if len(gaps) == 0 {
		return data, nil
	}
	// Only the gaps are asked for, so a chunk that the Parts cover whole is not fetched.
	if err := r.trees.ReadAt(ctx, o.record.Tree, gaps); err != nil {
		return nil, err
	}
	return data, nil
}
