package inode

import (
	"encoding/binary"
	"math"

	"strata/internal/dir"
	"strata/internal/tree"
	"strata/internal/vfs"
)

// Where the fields of a record begin (ADR 0065 §2). Every integer is big-endian.
const (
	generationAt = 0
	typeAt       = 8
	modeAt       = 10
	uidAt        = 12
	gidAt        = 16
	sizeAt       = 20
	usedAt       = 28
	atimeAt      = 36
	mtimeAt      = 44
	ctimeAt      = 52
	flagsAt      = 60 // the version in the upper 4 bits; the other 12 are reserved
	depthAt      = 62
	rootAt       = 64
	changeAt     = 96
	nlinkAt      = 104
	btimeAt      = 108
	attrsAt      = 116 // reserved
	inlineAt     = 148

	// In the inline bytes of an empty file: 8 bytes of a create verifier, and
	// then a 1 if there is one.
	verifierLen = 8

	// In the inline bytes of a directory: the number of its parent, the number of
	// its entries, and then the entries of a small one (ADR 0066 §2).
	parentLen = 8
	countLen  = 4

	maxMode   = 0o7777
	maxTarget = 4096 // bytes of a symlink's target
)

// The fields end where the record does. If tree.InlineSize or dir.InlineSize
// changes, the layout has to change too, and this stops the build.
var (
	_ = [1]struct{}{}[Size-inlineAt-tree.InlineSize]
	_ = [1]struct{}{}[Size-inlineAt-parentLen-countLen-dir.InlineSize]
)

// Record is a used record. It is comparable. It has no field for the version and the
// reserved bits, because a record with one that is not zero is not used but newer or
// damaged.
//
// Exclusive and Verifier are state without a table: only the step that makes an
// object sets them, and one event clears them, which is legal from either value
// (ADR 0065 §11, exemption E18).
type Record struct {
	Generation          uint64
	Type                vfs.FileType
	Mode, UID, GID      uint32
	ATime, MTime, CTime int64 // nanoseconds since 1970
	BTime               int64 // when the object was made; Change keeps it
	Change              uint64
	NLink               uint32
	Tree                tree.Root // Inline is content only. Zero for a directory
	Dir                 dir.Root  // of a directory, and zero for everything else
	Exclusive           bool      // Verifier holds a create verifier
	Verifier            [8]byte   // zero if Exclusive is false
	Parent              Number    // of a directory, and 0 for everything else
}

// Used is the bytes that the object counts for in the totals of the file. For a
// directory they are those of its entries (ADR 0066 §2).
func (r *Record) Used() uint64 {
	if r.Type == vfs.TypeDir {
		return r.Dir.Size
	}
	return r.Tree.Used
}

// ClearVerifier removes the create verifier. ADR 0041 §3 says which calls do so.
func (r *Record) ClearVerifier() {
	r.Exclusive = false
	r.Verifier = [8]byte{}
}

// raw returns the bytes of r. A value that a field of the record cannot hold is
// cut, and a value that has no place is left out. So the result is only good if
// Judge gives r back.
func (r *Record) raw() Raw {
	var raw Raw
	be := binary.BigEndian
	be.PutUint64(raw[generationAt:], r.Generation)
	be.PutUint16(raw[typeAt:], uint16(r.Type))
	be.PutUint16(raw[modeAt:], uint16(r.Mode))
	be.PutUint32(raw[uidAt:], r.UID)
	be.PutUint32(raw[gidAt:], r.GID)
	be.PutUint64(raw[usedAt:], r.Used())
	be.PutUint64(raw[atimeAt:], uint64(r.ATime))
	be.PutUint64(raw[mtimeAt:], uint64(r.MTime))
	be.PutUint64(raw[ctimeAt:], uint64(r.CTime))
	be.PutUint64(raw[changeAt:], r.Change)
	be.PutUint32(raw[nlinkAt:], r.NLink)
	be.PutUint64(raw[btimeAt:], uint64(r.BTime))

	inline := raw[inlineAt:]
	if r.Type == vfs.TypeDir {
		be.PutUint64(raw[sizeAt:], r.Dir.Size)
		be.PutUint16(raw[depthAt:], uint16(r.Dir.Depth))
		copy(raw[rootAt:changeAt], r.Dir.Name[:])
		be.PutUint64(inline, uint64(r.Parent))
		be.PutUint32(inline[parentLen:], r.Dir.Count)
		copy(inline[parentLen+countLen:], r.Dir.Inline[:])
		return raw
	}

	be.PutUint64(raw[sizeAt:], r.Tree.Size)
	be.PutUint16(raw[depthAt:], uint16(r.Tree.Depth))
	copy(raw[rootAt:changeAt], r.Tree.Name[:])
	copy(inline, r.Tree.Inline[:])
	if r.Exclusive {
		copy(inline[:verifierLen], r.Verifier[:])
		inline[verifierLen] = 1
	}
	return raw
}

// decode reads the fields of raw and judges nothing. What the inline bytes mean
// depends on the type, and for a file also on the size. The used of a directory
// has no place in the Record, so only the judge sees one that is not the size.
func decode(raw *Raw) Record {
	be := binary.BigEndian
	r := Record{
		Generation: be.Uint64(raw[generationAt:]),
		Type:       vfs.FileType(be.Uint16(raw[typeAt:])),
		Mode:       uint32(be.Uint16(raw[modeAt:])),
		UID:        be.Uint32(raw[uidAt:]),
		GID:        be.Uint32(raw[gidAt:]),
		ATime:      int64(be.Uint64(raw[atimeAt:])),
		MTime:      int64(be.Uint64(raw[mtimeAt:])),
		CTime:      int64(be.Uint64(raw[ctimeAt:])),
		BTime:      int64(be.Uint64(raw[btimeAt:])),
		Change:     be.Uint64(raw[changeAt:]),
		NLink:      be.Uint32(raw[nlinkAt:]),
	}
	size := be.Uint64(raw[sizeAt:])
	depth := uint32(be.Uint16(raw[depthAt:]))

	inline := raw[inlineAt:]
	if r.Type == vfs.TypeDir {
		r.Parent = Number(be.Uint64(inline))
		r.Dir = dir.Root{Size: size, Count: be.Uint32(inline[parentLen:]), Depth: depth}
		copy(r.Dir.Name[:], raw[rootAt:changeAt])
		copy(r.Dir.Inline[:], inline[parentLen+countLen:])
		return r
	}

	r.Tree = tree.Root{Size: size, Used: be.Uint64(raw[usedAt:]), Depth: depth}
	copy(r.Tree.Name[:], raw[rootAt:changeAt])
	if r.Type == vfs.TypeReg && size == 0 {
		// CheckRoot wants zeros here, so these bytes are kept from it and only
		// RuleVerifier judges them.
		copy(r.Verifier[:], inline[:verifierLen])
		r.Exclusive = inline[verifierLen] == 1
	} else {
		copy(r.Tree.Inline[:], inline)
	}
	return r
}

// Codec judges and makes records. It is a value, and holds only the layout of a
// regular file, which RuleTree needs. The zero Codec returns ErrInvalid.
type Codec struct {
	data tree.Layout // also that of a symlink's target (ADR 0064 §10)
}

// NewCodec returns ErrInvalid for the zero Layout, and for that of the inode
// file, which has no inline content.
func NewCodec(data tree.Layout) (Codec, error) {
	if data == (tree.Layout{}) || data == tree.InodeFileLayout() {
		return Codec{}, ErrInvalid
	}
	return Codec{data: data}, nil
}

// versionOf is the version of a record that is not all zero, or of the inode file's
// own record: the upper 4 bits of byte 60 (ADR 0067 §3). This release writes 0, and
// knows no other.
func versionOf(raw *Raw) uint8 {
	return raw[flagsAt] >> 4
}

// Judge says what raw is as the record of n. The Record is valid only for
// StateUsed. StateDamaged comes with a *RecordError, and StateNewer with a
// *VersionError. For n above MaxNumber it returns the zero State and ErrInvalid.
func (c Codec) Judge(n Number, raw *Raw) (State, Record, error) {
	if c == (Codec{}) || n > MaxNumber {
		return 0, Record{}, ErrInvalid
	}
	if *raw == (Raw{}) {
		return StateFree, Record{}, nil
	}
	// This comes before every rule, since another version can give each other byte
	// another meaning.
	if v := versionOf(raw); v != 0 {
		return StateNewer, Record{}, &VersionError{Number: n, Version: v}
	}
	r := decode(raw)
	if rule, err := c.brokenRule(n, raw, &r); rule != 0 {
		return StateDamaged, Record{}, &RecordError{Number: n, Rule: rule, Err: err}
	}
	return StateUsed, r, nil
}

// brokenRule returns the first rule of ADR 0065 §2 that raw breaks as the record
// of n, or 0. r is raw decoded, and raw is of version 0 and not all zero. The error
// is that of the layout's CheckRoot for RuleTree, or that of dir.CheckRoot for
// RuleDirectory.
func (c Codec) brokenRule(n Number, raw *Raw, r *Record) (Rule, error) {
	isDir := r.Type == vfs.TypeDir
	switch {
	case n == 0:
		return RuleZero, nil
	case !isDir && r.Type != vfs.TypeReg && r.Type != vfs.TypeLnk:
		return RuleType, nil
	case n == Root && !isDir:
		return RuleRoot, nil
	case r.Generation == 0:
		return RuleGeneration, nil
	case r.Mode > maxMode:
		return RuleMode, nil
	case r.NLink == 0 || isDir && r.NLink == 1:
		return RuleNLink, nil
	case r.Change == 0 || r.Change > math.MaxInt64:
		return RuleChange, nil
	case !onlyZeros(raw[flagsAt:depthAt]) || !onlyZeros(raw[attrsAt:inlineAt]):
		return RuleReserved, nil
	case isDir:
		return brokenDirRule(n, raw, r)
	}

	if err := c.data.CheckRoot(r.Tree); err != nil {
		return RuleTree, err
	}
	size := r.Tree.Size
	switch {
	case r.Type == vfs.TypeLnk:
		if size == 0 || size > maxTarget || r.Tree.Depth > 0 {
			return RuleTarget, nil
		}
	case size == 0:
		inline := raw[inlineAt:]
		if inline[verifierLen] > 1 ||
			!r.Exclusive && r.Verifier != [8]byte{} ||
			!onlyZeros(inline[verifierLen+1:]) {
			return RuleVerifier, nil
		}
	}
	return 0, nil
}

// brokenDirRule is the part of brokenRule that only a directory has. The rules of
// what it holds are those of ADR 0066 §9.
func brokenDirRule(n Number, raw *Raw, r *Record) (Rule, error) {
	// The root directory is its own parent, and no other directory is.
	if r.Parent == 0 || r.Parent > MaxNumber || (n == Root) != (r.Parent == n) {
		return RuleParent, nil
	}
	// r has only the size, so the bytes are compared. CheckRoot cannot see this.
	if binary.BigEndian.Uint64(raw[usedAt:]) != r.Dir.Size {
		return RuleDirectory, nil
	}
	if err := dir.CheckRoot(r.Dir); err != nil {
		return RuleDirectory, err
	}
	return 0, nil
}

// onlyZeros reports whether every byte of b is zero.
func onlyZeros(b []byte) bool {
	for _, v := range b {
		if v != 0 {
			return false
		}
	}
	return true
}
