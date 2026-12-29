// Package policy decides what a caller may do to a filesystem object, as one
// table of rules that can be tested exhaustively without a filesystem.
//
// Every decision here is pure: it takes no lock, does no I/O, logs nothing,
// modifies nothing it is given and allocates nothing when it allows, so a
// filesystem may evaluate a policy inside whatever lock it holds. A refusal of
// a client is a bare vfs.Status, which the NFS layer passes to the client
// unchanged. OpenFilesystem judges the operator who starts a run, and no
// client. So its refusals are errors of this package that say what is wrong
// with the key, and it returns vfs.ErrServerFault only for a Protection that it
// does not know. EffectiveCaller, which says who a caller acts as rather than
// what it may do, is as pure, but copies a gid list that holds 0.
//
// Spec: docs/adr/0014-state-machines-are-tables-and-permission-checks-are-policies.md §4, §5;
// docs/adr/0025-a-files-owner-may-read-and-write-it-whatever-its-mode.md §1, §2, §3;
// docs/adr/0026-in-a-sticky-directory-only-an-owner-removes-or-renames-an-entry.md §1, §2;
// docs/adr/0027-access-grants-only-what-the-operations-allow.md §1, §2, §3;
// docs/adr/0029-only-a-regular-file-is-read-written-or-given-a-size.md §1, §3;
// docs/adr/0031-only-the-owner-or-root-sets-a-time-the-client-chooses.md §2;
// docs/adr/0043-a-claim-to-be-root-is-squashed-unless-the-operator-allows-it.md §1, §2;
// docs/adr/0062-client-side-encryption-derives-every-key-from-one-key-file-and-a-configuration-object-says-how-to-open-the-bucket.md §10;
// docs/adr/0077-a-create-that-opens-an-existing-file-is-judged-as-that-open.md §2
package policy

import (
	"slices"

	"strata/internal/vfs"
)

// Nobody is the uid and gid that a claim to be root is squashed to. It is also
// what a call with no AUTH_SYS credential acts as (ADR 0043 §1).
const Nobody uint32 = 65534

// EffectiveCaller is the caller that a claimed identity acts as. With
// allowRoot it is claimed itself. Otherwise the uid, the gid and each
// supplementary gid that is 0 becomes Nobody, and every other id passes as
// sent. Gid 0 is squashed whatever the uid, since a caller in group 0 could
// otherwise make a set-group-ID program in root's group (ADR 0043 §1).
//
// It never writes to claimed.GIDs, which the caller still holds as the claim:
// it copies the list if an element is 0, and otherwise returns it as it is and
// allocates nothing.
//
// Spec: docs/adr/0043-a-claim-to-be-root-is-squashed-unless-the-operator-allows-it.md §2
func EffectiveCaller(claimed vfs.Caller, allowRoot bool) vfs.Caller {
	if allowRoot {
		return claimed
	}
	c := claimed
	if c.UID == 0 {
		c.UID = Nobody
	}
	if c.GID == 0 {
		c.GID = Nobody
	}
	if slices.Contains(c.GIDs, 0) {
		c.GIDs = slices.Clone(c.GIDs)
		for i, g := range c.GIDs {
			if g == 0 {
				c.GIDs[i] = Nobody
			}
		}
	}
	return c
}

// Perm is a set of the three Unix permission bits.
type Perm uint32

const (
	PermExec  Perm = 1
	PermWrite Perm = 2
	PermRead  Perm = 4
)

// permAll is every bit a Perm may have; Permits refuses a want with any other.
const permAll = PermRead | PermWrite | PermExec

// Object is the part of an inode a permission check reads.
type Object struct {
	Type     vfs.FileType
	Mode     uint32
	UID, GID uint32
}

// InGroup reports whether gid is c's primary group or one of its
// supplementary groups.
func InGroup(c vfs.Caller, gid uint32) bool {
	if c.GID == gid {
		return true
	}
	for _, g := range c.GIDs {
		if g == gid {
			return true
		}
	}
	return false
}

// Permits applies the classic Unix mode check. Only the low nine bits of the
// mode count. Root may read and write anything, but execute still needs some
// execute bit on a non-directory, as on Unix. Anyone else is judged by exactly
// one class: the owner's bits, else the group's, else the other bits.
//
// A want with a bit outside permAll fails closed for every caller, root
// included. No caller passes one; refusing it keeps a mistaken mask from
// reading as root's blanket permission.
func Permits(c vfs.Caller, o Object, want Perm) bool {
	if want&^permAll != 0 {
		return false
	}
	mode := o.Mode & 0o777
	if c.UID == 0 {
		return want&PermExec == 0 || o.Type == vfs.TypeDir || mode&0o111 != 0
	}
	var bits uint32
	switch {
	case c.UID == o.UID:
		bits = (mode >> 6) & 7
	case InGroup(c, o.GID):
		bits = (mode >> 3) & 7
	default:
		bits = mode & 7
	}
	return Perm(bits)&want == want
}

// Op is the operation a Request asks about.
type Op uint8

const (
	OpRead Op = iota + 1
	OpWrite
	OpTruncate
	OpChmod
	OpChown
	OpChgrp
	OpSetTimes
	OpLookup
	OpReadDir
	OpAddEntry
	OpRemoveEntry
	OpRename

	// OpExecute asks whether a caller may execute an object. No operation
	// makes it, since a client executes a file by reading it; only ACCESS
	// asks it, for its EXECUTE bit (ADR 0027 §1, §2).
	OpExecute

	// OpOpenByCreate asks whether a caller may have the file that its CREATE
	// has found under the name (ADR 0077 §2). Object is that file, and Size
	// says what the call asks of its size.
	OpOpenByCreate
)

// SizeAsk is what a CREATE asks of the size of the file that it finds.
type SizeAsk uint8

const (
	SizeNotAsked SizeAsk = iota // the call has no size
	SizeSame                    // the size that the file has
	SizeOther                   // another size
)

// Request is one question to a Policy. A field added later must mean, when
// left zero, what the request meant before the field existed.
type Request struct {
	Op     Op
	Caller vfs.Caller

	// Object is what the call acts on: for OpLookup, OpReadDir, OpAddEntry and
	// OpRemoveEntry the directory, and for OpRename the source directory.
	Object Object

	// Dst is OpRename's target directory.
	Dst Object

	// UID is the owner OpChown asks for.
	UID uint32

	// GID is the group OpChgrp asks for.
	GID uint32

	// Entry is the object whose name the call takes out of Object: the one
	// OpRemoveEntry removes, and the one OpRename moves. Nil when the call
	// takes none out.
	Entry *Object

	// Replaced is the object whose name OpRename takes out of Dst, to put the
	// object it moves in its place. Nil when it replaces none.
	Replaced *Object

	// Advisory marks a request made for ACCESS: it asks what a client should
	// let the caller open or attempt, ahead of any call, and nothing is done
	// on its answer. A file row answers it by the mode alone, with neither the
	// owner override nor the read that execute permission gives, which stand
	// in for a descriptor a client already holds open. Nor does a file row
	// refuse it for an object that is neither a regular file nor a directory,
	// as it refuses the same request without the mark: ACCESS still reports
	// such an object's mode, whose bits speak for what a client does with it
	// by other means, such as reading a symlink (ADR 0029 §1, §3). Every other
	// row answers it as it answers the same request without the mark. It is
	// false on every request a call makes (ADR 0027 §2, §3).
	Advisory bool

	// Touch marks an OpSetTimes whose call sets both times, the access time
	// and the modification time, to the server's current time. It is false for
	// every other OpSetTimes: one that sets either time to a value the caller
	// gives, and one that sets only one time. Only the OpSetTimes row reads it
	// (ADR 0031 §2).
	Touch bool

	// Size is what the call asks of the size of Object. Only the
	// OpOpenByCreate row reads it (ADR 0077 §2).
	Size SizeAsk
}

// Policy decides a Request: nil allows it, and any other error refuses it.
type Policy interface {
	Check(r Request) error
}

// Func adapts a function to a Policy.
type Func func(r Request) error

// Check calls f once and returns its result.
func (f Func) Check(r Request) error {
	return f(r)
}

// allOf is the conjunction All returns.
type allOf []Policy

// All returns a Policy that asks each of ps in order and returns the first
// refusal unchanged, asking none after it. With no policies it allows
// everything, as a conjunction of no checks does. It keeps its own copy of ps.
//
// It panics if any of ps is nil or a nil Func: caught here, a nil policy
// cannot surface as a panic inside a lock at request time.
func All(ps ...Policy) Policy {
	own := make(allOf, len(ps))
	for i, p := range ps {
		if p == nil {
			panic("policy: All given a nil Policy")
		}
		if f, ok := p.(Func); ok && f == nil {
			panic("policy: All given a nil Func")
		}
		own[i] = p
	}
	return own
}

func (a allOf) Check(r Request) error {
	for _, p := range a {
		if err := p.Check(r); err != nil {
			return err
		}
	}
	return nil
}

// unixRules is the Policy Unix returns. It holds no state, so every value of
// it decides alike.
type unixRules struct{}

// Unix returns the classic Unix rules. It is a function rather than an
// exported variable so that there is no package-level authority an importer
// could reassign for every caller at once.
func Unix() Policy {
	return unixRules{}
}

// Check applies the row for r.Op, in which the first check that fails gives
// the refusal. The type checks come first, and blobfs relies on them: past
// them it treats Object, and for OpRename Dst, as the type the operation
// needs. An Op with no row fails closed with vfs.ErrServerFault, for every
// caller, since it is a fault in the code that built the request rather than
// a judgement of the caller.
//
// The three file rows, OpRead, OpWrite and OpTruncate, are ADR 0029 §1's,
// since it gave them their second line: past the directory's vfs.ErrIsDir, a
// request that is not advisory, for an object that is not a regular file, is
// refused with vfs.ErrInval before any permission is looked at. Past that
// line they are ADR 0025 §1's, not ADR 0014 §5's: they allow a regular file's
// owner, and OpRead a caller whom the mode gives execute, past what Permits
// gives. ADR 0027 §2 keeps both departures, and ADR 0029 §1 the second line,
// from a request marked Advisory, which these rows alone read, so ACCESS gets
// the mode's verdict from them, whatever the object's type.
//
// The OpExecute row is ADR 0027 §2's: vfs.ErrIsDir for a directory, else
// Permits with PermExec. Only ACCESS asks it.
//
// The OpRemoveEntry and OpRename rows are ADR 0026 §1's: past ADR 0014 §5's
// type and mode checks, which they keep as their first lines, they refuse with
// vfs.ErrPerm a caller who would take an entry's name out of a sticky
// directory and is neither root nor an owner. A request that sets neither
// Entry nor Replaced is answered as before those fields existed. OpAddEntry's
// row is still ADR 0014 §5's.
//
// The OpSetTimes row is ADR 0031 §2's, the first line that holds deciding:
// nil for root or the owner, whatever the request and the object; vfs.ErrPerm
// for anyone else unless the request is marked Touch, since a time the caller
// chooses, or one time set alone, wants ownership that no mode gives;
// vfs.ErrAcces for a touch of an object that is neither a regular file nor a
// directory, whose write permission nothing else honours; nil for a touch
// with write permission by Permits; and vfs.ErrAcces otherwise.
//
// The OpOpenByCreate row is ADR 0077 §2's, and openByCreate has its lines. It
// answers an advisory request as any other, and ACCESS never asks it.
func (unixRules) Check(r Request) error {
	c, o := r.Caller, r.Object
	switch r.Op {
	case OpRead:
		return fileAccess(c, o, PermRead, r.Advisory)
	case OpWrite, OpTruncate:
		return fileAccess(c, o, PermWrite, r.Advisory)
	case OpChmod:
		if !rootOrOwner(c, o) {
			return vfs.ErrPerm
		}
		return nil
	case OpChown:
		if !rootOrOwner(c, o) {
			return vfs.ErrPerm
		}
		// Only root may give a file away.
		if c.UID != 0 && r.UID != o.UID {
			return vfs.ErrPerm
		}
		return nil
	case OpChgrp:
		if !rootOrOwner(c, o) {
			return vfs.ErrPerm
		}
		if c.UID != 0 && !InGroup(c, r.GID) {
			return vfs.ErrPerm
		}
		return nil
	case OpSetTimes:
		return setTimes(c, o, r.Touch)
	case OpLookup:
		return dirAccess(c, o, PermExec)
	case OpReadDir:
		return dirAccess(c, o, PermRead)
	case OpAddEntry:
		return dirAccess(c, o, PermWrite|PermExec)
	case OpRemoveEntry:
		if err := dirAccess(c, o, PermWrite|PermExec); err != nil {
			return err
		}
		return stickyTakeOut(c, o, r.Entry)
	case OpRename:
		if o.Type != vfs.TypeDir || r.Dst.Type != vfs.TypeDir {
			return vfs.ErrNotDir
		}
		if !Permits(c, o, PermWrite|PermExec) || !Permits(c, r.Dst, PermWrite|PermExec) {
			return vfs.ErrAcces
		}
		// The source's bit guards the entry moved, then the target's the
		// entry replaced, so a rename across directories is judged in each
		// for what it takes out of that one.
		if err := stickyTakeOut(c, o, r.Entry); err != nil {
			return err
		}
		return stickyTakeOut(c, r.Dst, r.Replaced)
	case OpExecute:
		if o.Type == vfs.TypeDir {
			return vfs.ErrIsDir
		}
		if !Permits(c, o, PermExec) {
			return vfs.ErrAcces
		}
		return nil
	case OpOpenByCreate:
		return openByCreate(c, o, r.Size)
	}
	return vfs.ErrServerFault
}

// fileAccess is the row of an operation on a file's contents: want is PermRead
// for OpRead, and PermWrite for OpWrite and OpTruncate. The first line that
// holds decides (ADR 0025 §1; ADR 0029 §1):
//
//  1. vfs.ErrIsDir, if o is a directory, before any permission is looked at;
//  2. vfs.ErrInval, if the request is not advisory and o is not a regular
//     file, for every caller, root included, and before any permission is
//     looked at. A read, a write and a size change are for a regular file
//     (RFC 1813 §3.3.6, §3.3.7), so the caller is told the true reason,
//     which no change of mode or owner would cure;
//  3. nil, if Permits(c, o, want);
//  4. nil, if the request is not advisory, o is a regular file and c is its
//     owner, c.UID == o.UID. A stateless server cannot see that the owner
//     already holds the file open, so it lets the owner past the mode (RFC
//     1813 §4.4);
//  5. for a read alone, nil, if the request is not advisory, o is a regular
//     file and Permits(c, o, PermExec), since a server cannot tell a page-in
//     from a read (ADR 0025 §2);
//  6. vfs.ErrAcces otherwise.
//
// Line 2 reads o.Type and the mark alone, and blobfs relies on it as on line
// 1: past it, a call's request names a regular file, so no call gives any
// other object a size or file data (ADR 0029 §7). Lines 4 and 5 live here
// rather than in Permits so that every other row still answers from the mode
// alone. An advisory request skips lines 2, 4 and 5, so AccessBits gets the
// mode's verdict from this row: lines 4 and 5 because ACCESS is a client's
// check at open, which neither departure speaks for (ADR 0027 §2, §3), and
// line 2 because ACCESS still reports the mode of an object that is neither
// a regular file nor a directory, for what a client does with it by other
// means, such as reading a symlink (ADR 0029 §3).
func fileAccess(c vfs.Caller, o Object, want Perm, advisory bool) error {
	if o.Type == vfs.TypeDir {
		return vfs.ErrIsDir
	}
	if !advisory && o.Type != vfs.TypeReg {
		return vfs.ErrInval
	}
	if Permits(c, o, want) {
		return nil
	}
	if !advisory && o.Type == vfs.TypeReg {
		if c.UID == o.UID {
			return nil
		}
		if want == PermRead && Permits(c, o, PermExec) {
			return nil
		}
	}
	return vfs.ErrAcces
}

// dirAccess is the row of an operation on a directory's entries.
func dirAccess(c vfs.Caller, o Object, want Perm) error {
	if o.Type != vfs.TypeDir {
		return vfs.ErrNotDir
	}
	if !Permits(c, o, want) {
		return vfs.ErrAcces
	}
	return nil
}

// stickyTakeOut is lines 3 and 4 of ADR 0026 §1's rows: in a directory whose
// mode has 0o1000 set, only root, the directory's owner or the owner of the
// object the entry names may take the entry's name out of it. A nil entry
// takes nothing out. Of the entry it reads the UID alone, since the rule is
// about owners: not its type, its mode or its group, and no group of c makes
// c an owner. It neither writes through entry nor keeps it.
func stickyTakeOut(c vfs.Caller, dir Object, entry *Object) error {
	if entry == nil || dir.Mode&0o1000 == 0 {
		return nil
	}
	if rootOrOwner(c, dir) || c.UID == entry.UID {
		return nil
	}
	return vfs.ErrPerm
}

// setTimes is the OpSetTimes row (ADR 0031 §2). The first line that holds
// decides:
//
//  1. nil, if c is root or o's owner, whatever touch and o's type and mode;
//  2. vfs.ErrPerm, if touch is false: a time the caller chooses, or one time
//     set alone, wants ownership, which no mode gives (POSIX futimens);
//  3. vfs.ErrAcces, if o is neither a regular file nor a directory, since
//     nothing else honours write permission on such an object (ADR 0031 §5);
//  4. nil, if Permits(c, o, PermWrite);
//  5. vfs.ErrAcces otherwise.
//
// Line 2 comes before line 3 so that a client time's answer does not depend
// on the type.
func setTimes(c vfs.Caller, o Object, touch bool) error {
	if rootOrOwner(c, o) {
		return nil
	}
	if !touch {
		return vfs.ErrPerm
	}
	if o.Type != vfs.TypeReg && o.Type != vfs.TypeDir {
		return vfs.ErrAcces
	}
	if Permits(c, o, PermWrite) {
		return nil
	}
	return vfs.ErrAcces
}

// openByCreate is the OpOpenByCreate row (ADR 0077 §2). The first line that
// holds decides:
//
//  1. vfs.ErrIsDir, if o is a directory;
//  2. vfs.ErrInval, if o is not a regular file;
//  3. vfs.ErrServerFault, if size is none of the three values, for every
//     caller, root included, since it is a fault in the code that built the
//     request;
//  4. nil, if size is not SizeOther and c is o's owner, c.UID == o.UID. The
//     call can be the one that made the file, sent again, and the file can
//     have a mode that gives its owner nothing;
//  5. nil, if Permits(c, o, PermWrite);
//  6. nil, if size is SizeNotAsked and Permits(c, o, PermRead);
//  7. vfs.ErrAcces otherwise. Every open asks for reading or writing, so a
//     caller who may only execute the file has no open that could succeed.
//
// Line 4 is for the owner alone, since a creation gives the file to its caller:
// nobody else but root can have made it, and root passes at line 5.
func openByCreate(c vfs.Caller, o Object, size SizeAsk) error {
	if o.Type == vfs.TypeDir {
		return vfs.ErrIsDir
	}
	if o.Type != vfs.TypeReg {
		return vfs.ErrInval
	}
	if size > SizeOther {
		return vfs.ErrServerFault
	}
	if size != SizeOther && c.UID == o.UID {
		return nil
	}
	if Permits(c, o, PermWrite) {
		return nil
	}
	if size == SizeNotAsked && Permits(c, o, PermRead) {
		return nil
	}
	return vfs.ErrAcces
}

// rootOrOwner reports whether c is root or owns o.
func rootOrOwner(c vfs.Caller, o Object) bool {
	return c.UID == 0 || c.UID == o.UID
}

// accessRow is one bit of an ACCESS table: the requests the bit names, asked
// in order, and whether the bit names a change. A zero Op ends the list, so a
// row whose first Op is zero has no requests and is never granted.
type accessRow struct {
	bit    uint32
	change bool
	ops    [2]Op
}

// accessDir is ADR 0027 §1's table for a directory, and accessOther its table
// for every other type, valid or not. Each is in ascending order of its bits,
// the order AccessBits asks in, and is a fixed array so that walking it
// allocates nothing. Nothing writes either.
var accessDir = [...]accessRow{
	{bit: vfs.AccessRead, ops: [2]Op{OpReadDir}},
	{bit: vfs.AccessLookup, ops: [2]Op{OpLookup}},
	{bit: vfs.AccessModify, change: true, ops: [2]Op{OpRename}},
	{bit: vfs.AccessExtend, change: true, ops: [2]Op{OpAddEntry}},
	{bit: vfs.AccessDelete, change: true, ops: [2]Op{OpRemoveEntry}},
	{bit: vfs.AccessExecute},
}

var accessOther = [...]accessRow{
	{bit: vfs.AccessRead, ops: [2]Op{OpRead}},
	{bit: vfs.AccessLookup},
	{bit: vfs.AccessModify, change: true, ops: [2]Op{OpWrite, OpTruncate}},
	{bit: vfs.AccessExtend, change: true, ops: [2]Op{OpWrite}},
	{bit: vfs.AccessDelete},
	{bit: vfs.AccessExecute, ops: [2]Op{OpExecute}},
}

// AccessBits is the ACCESS answer p gives c for o, as the bits of want among
// the six vfs.Access bits. It grants a bit only if p allows every request the
// operations the bit names would make, so ACCESS has no predicate of its own,
// and only if the bit names no change or mutable is true. mutable is what the
// caller knows of the mount, and its zero value grants no change (ADR 0027
// §1, §2, §4).
//
// Every request it asks is marked Advisory, so the file rows answer by the
// mode alone, with neither the owner override nor the read that execute
// permission gives, which ACCESS must not report (ADR 0027 §3; RFC 1813 §4.4).
// A bit that has no requests, is not wanted, or names a change on a mount that
// takes none is not asked about at all, and a bit stops at its first refusal,
// so one call asks p at most five requests. It returns no error: a refusal
// withholds a bit and fails nothing.
func AccessBits(p Policy, c vfs.Caller, o Object, want uint32, mutable bool) uint32 {
	table := &accessOther
	if o.Type == vfs.TypeDir {
		table = &accessDir
	}
	var granted uint32
	for i := range table {
		row := &table[i]
		if want&row.bit == 0 || row.ops[0] == 0 || (row.change && !mutable) {
			continue
		}
		allowed := true
		for _, op := range row.ops {
			if op == 0 {
				break
			}
			r := Request{Op: op, Caller: c, Object: o, Advisory: true}
			if op == OpRename {
				// The one rename a directory's MODIFY names is within it.
				r.Dst = o
			}
			if p.Check(r) != nil {
				allowed = false
				break
			}
		}
		if allowed {
			granted |= row.bit
		}
	}
	return granted
}
