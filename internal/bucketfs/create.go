package bucketfs

// How a directory gets a new object, and which names a call can give. One function makes every
// object, so that no two kinds of creation can differ in the order of their refusals.
//
// Spec: docs/adr/0069-the-new-backend-answers-each-call-from-one-view-and-a-read-waits-while-the-store-is-away.md §5, §6, §8;
// docs/adr/0066-a-directory-is-sorted-by-a-keyed-hash-and-cut-by-halving-so-equal-entries-give-an-equal-tree.md §7, §9;
// docs/adr/0077-a-create-that-opens-an-existing-file-is-judged-as-that-open.md §1, §2, §3, §4, §5

import (
	"context"
	"strings"
	"unicode/utf8"

	"strata/internal/dir"
	"strata/internal/inode"
	"strata/internal/policy"
	"strata/internal/vfs"
)

// maxName is the most bytes that a name can have.
const maxName = 255

// checkName refuses a name that no entry can have. It is enough for a name that a call only
// looks for.
func checkName(name string) error {
	switch {
	case name == "" || name == "." || name == "..":
		return vfs.ErrInval
	case len(name) > maxName:
		return vfs.ErrNameTooLong
	case strings.ContainsAny(name, "/\x00"):
		return vfs.ErrInval
	}
	return nil
}

// checkNewName is checkName for a name that a call adds, which must be valid UTF-8 too.
func checkNewName(name string) error {
	if err := checkName(name); err != nil {
		return err
	}
	if !utf8.ValidString(name) {
		return vfs.ErrInval
	}
	return nil
}

// creation is what newObject makes, and what it does if the name is there.
type creation struct {
	kind      vfs.FileType
	mode      uint32   // if the call sets none
	mustBeNew bool     // any object that has the name refuses the call
	verifier  *[8]byte // of CreateExclusive, else nil
	target    []byte   // of a symlink
}

// opens says whether the creation opens a regular file that has the name already.
func (w *creation) opens() bool {
	return !w.mustBeNew && w.verifier == nil
}

// Create makes a regular file with the size that sa sets. If excl is false and the name is
// there, it opens the regular file that has it, if the mode of that file lets c do so, and
// gives it that size.
func (f *FS) Create(ctx context.Context, c vfs.Caller, dir vfs.Handle, name string, sa vfs.SetAttr, excl bool) (vfs.Handle, vfs.Attr, error) {
	return f.newObject(ctx, c, dir, name, sa, creation{kind: vfs.TypeReg, mode: 0o644, mustBeNew: excl})
}

// CreateExclusive makes a regular file that holds verf, or finds the one that an earlier copy
// of the same call made.
func (f *FS) CreateExclusive(ctx context.Context, c vfs.Caller, dir vfs.Handle, name string, verf [8]byte) (vfs.Handle, vfs.Attr, error) {
	return f.newObject(ctx, c, dir, name, vfs.SetAttr{}, creation{kind: vfs.TypeReg, mode: 0o644, verifier: &verf})
}

// Mkdir makes a directory.
func (f *FS) Mkdir(ctx context.Context, c vfs.Caller, dir vfs.Handle, name string, sa vfs.SetAttr) (vfs.Handle, vfs.Attr, error) {
	return f.newObject(ctx, c, dir, name, sa, creation{kind: vfs.TypeDir, mode: 0o755, mustBeNew: true})
}

// Symlink makes a symbolic link. Its target is judged before everything else (ADR 0052).
func (f *FS) Symlink(ctx context.Context, c vfs.Caller, dir vfs.Handle, name, target string, sa vfs.SetAttr) (vfs.Handle, vfs.Attr, error) {
	switch {
	case target == "":
		return nil, vfs.Attr{}, vfs.ErrInval
	case len(target) > vfs.MaxSymlinkTarget:
		return nil, vfs.Attr{}, vfs.ErrNameTooLong
	case !utf8.ValidString(target):
		return nil, vfs.Attr{}, vfs.ErrInval
	}
	return f.newObject(ctx, c, dir, name, sa, creation{kind: vfs.TypeLnk, mode: 0o777, mustBeNew: true, target: []byte(target)})
}

// newObject makes the object of every creation. It ignores the times in sa, and applies the
// size only to a regular file, in the step that makes or opens it.
//
// Exemption E18 (docs/adr/exemptions.md) covers the create verifier. This is the one place
// that sets it.
func (f *FS) newObject(ctx context.Context, c vfs.Caller, dir vfs.Handle, name string, sa vfs.SetAttr, want creation) (vfs.Handle, vfs.Attr, error) {
	if err := f.mayChange(ctx); err != nil {
		return nil, vfs.Attr{}, err
	}
	if err := checkNewName(name); err != nil {
		return nil, vfs.Attr{}, err
	}
	if want.kind == vfs.TypeReg {
		if err := f.checkSize(sa.Size); err != nil {
			return nil, vfs.Attr{}, err
		}
	}
	if sa.Guard != nil {
		return nil, vfs.Attr{}, vfs.ErrInval
	}
	at, err := decodeHandle(dir)
	if err != nil {
		return nil, vfs.Attr{}, err
	}
	if want.mustBeNew {
		if err := f.lookAtName(ctx, c, dir, name, policy.OpAddEntry); err != nil {
			return nil, vfs.Attr{}, err
		}
	}

	// One for the call and not for the run, since the runs of a step should not differ.
	generation := inode.NewGeneration()
	var answer vfs.Handle
	var attr vfs.Attr
	err = f.apply(ctx, at.number, f.namespaceCall(), func(s *stepRun) error {
		answer, attr = nil, vfs.Attr{}
		o, err := s.makeObject(c, at, name, sa, want, generation)
		if err != nil {
			return err
		}
		answer, attr, err = f.found(&o)
		return err
	})
	if err != nil {
		return nil, vfs.Attr{}, err
	}
	return answer, attr, nil
}

// makeObject is the step of newObject. It returns the new object, or the one that has the name
// if that is the answer.
func (s *stepRun) makeObject(c vfs.Caller, at handle, name string, sa vfs.SetAttr, want creation, generation uint64) (object, error) {
	d, err := s.resolve(at)
	if err != nil {
		return object{}, err
	}
	if d.number == inode.Root && name == snapshotName {
		return object{}, vfs.ErrInval
	}
	// To open a file that is there, search permission is enough (ADR 0077 §4).
	ask := policy.Request{Op: policy.OpAddEntry, Caller: c, Object: d.policyObject()}
	if want.opens() {
		ask.Op = policy.OpLookup
	}
	if err := policy.Unix().Check(ask); err != nil {
		return object{}, err
	}
	e, isThere, err := s.Lookup(d.number, name)
	if err != nil {
		return object{}, err
	}
	if isThere {
		return s.existing(c, &d, e, sa.Size, want)
	}
	if want.opens() {
		ask.Op = policy.OpAddEntry
		if err := policy.Unix().Check(ask); err != nil {
			return object{}, err
		}
	}

	r := inode.Record{
		Generation: generation,
		Type:       want.kind,
		Mode:       want.mode,
		ATime:      s.now,
		MTime:      s.now,
		CTime:      s.now,
		BTime:      s.now,
		Change:     s.Counter(),
	}
	if sa.Mode != nil {
		r.Mode = *sa.Mode
	}
	r.Mode &= modeBits
	if want.kind == vfs.TypeDir {
		r.Parent = d.number
	}
	if want.verifier != nil {
		r.Exclusive, r.Verifier = true, *want.verifier
	}
	r.UID, r.GID = ownersOfNew(c, sa, policy.Object{Type: r.Type, Mode: r.Mode, UID: c.UID, GID: c.GID})

	// Before Create, which judges the count of the record at once.
	if _, err := inode.Relink(&r, nil, &d.record); err != nil {
		return object{}, err
	}
	n, err := s.Create(d.number, r)
	if err != nil {
		return object{}, err
	}
	if err := s.Link(d.number, name, n, r.Type); err != nil {
		return object{}, err
	}
	if want.kind == vfs.TypeLnk {
		if err := s.Write(n, 0, want.target); err != nil {
			return object{}, err
		}
	}
	if want.kind == vfs.TypeReg && sa.Size != nil && *sa.Size > 0 {
		if err := s.Resize(n, *sa.Size); err != nil {
			return object{}, err
		}
	}
	d.record.MTime, d.record.CTime = s.now, s.now
	if err := s.save(&d); err != nil {
		return object{}, err
	}
	// Looked up again, since the target of a symlink or the call has given it a size.
	return s.resolve(handle{number: n, generation: generation})
}

// existing decides what a creation by c does with entry e of directory d, which has its name.
// size is that of the call, or nil. A creation that opens the file gives it that size, also if
// the file has it already: the times move then too (ADR 0077 §1). Nothing else changes the file,
// and nothing changes the directory.
func (s *stepRun) existing(c vfs.Caller, d *object, e dir.Entry, size *uint64, want creation) (object, error) {
	if want.mustBeNew {
		// The record is not read, so a lost one cannot hide that the name is taken.
		return object{}, vfs.ErrExist
	}
	o, err := s.objectOfEntry(d, e)
	if err != nil {
		return object{}, err
	}
	r := &o.record
	if r.Type != vfs.TypeReg {
		return object{}, vfs.ErrExist
	}
	if !want.opens() {
		if !r.Exclusive || r.Verifier != *want.verifier {
			return object{}, vfs.ErrExist
		}
		return o, nil
	}
	ask := policy.Request{Op: policy.OpOpenByCreate, Caller: c, Object: o.policyObject(), Size: sizeAskOf(&o, size)}
	if err := policy.Unix().Check(ask); err != nil {
		return object{}, err
	}
	if size == nil {
		return o, nil
	}
	return s.setAttributes(o, &vfs.SetAttr{Size: size})
}

// sizeAskOf says what a call with this size asks of the size of o. size is nil if the call has
// none.
func sizeAskOf(o *object, size *uint64) policy.SizeAsk {
	switch {
	case size == nil:
		return policy.SizeNotAsked
	case *size == o.size:
		return policy.SizeSame
	}
	return policy.SizeOther
}

// objectOfEntry returns the object that entry e of directory d names. An entry whose record is
// free is a mismatch here, as is one of another type or parent.
func (s *stepRun) objectOfEntry(d *object, e dir.Entry) (object, error) {
	o, isThere, err := s.find(inode.Number(e.Number))
	if err != nil {
		return object{}, err
	}
	if err := s.match(d, e, &o, isThere); err != nil {
		return object{}, err
	}
	return o, nil
}

// ownersOfNew returns the owner and the group of a new object. own is that object as c would
// own it. Both questions are about own, so the answer to one does not depend on the other.
//
// A refusal leaves the id of c and is no error: the client has asked for an object, and gets
// one (ADR 0028).
func ownersOfNew(c vfs.Caller, sa vfs.SetAttr, own policy.Object) (uid, gid uint32) {
	uid, gid = own.UID, own.GID
	if sa.UID != nil && policy.Unix().Check(policy.Request{Op: policy.OpChown, Caller: c, Object: own, UID: *sa.UID}) == nil {
		uid = *sa.UID
	}
	if sa.GID != nil && policy.Unix().Check(policy.Request{Op: policy.OpChgrp, Caller: c, Object: own, GID: *sa.GID}) == nil {
		gid = *sa.GID
	}
	return uid, gid
}
