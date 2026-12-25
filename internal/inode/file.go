package inode

// The inode file: its own record, and the reads of its blocks. How a change of it
// is made is in edit.go.
//
// Spec: docs/adr/0065-a-handle-is-a-number-and-a-random-generation-and-a-new-inode-goes-near-its-directory.md §3, §12

import (
	"context"
	"encoding/binary"
	"math"

	"strata/internal/tree"
)

const (
	// blockSize is the length of an inode-file block. It is the slot of
	// tree.InodeFileLayout, so the index of a block is that of its slot.
	blockSize = Size * PerBlock

	// maxBlock is the block of MaxNumber.
	maxBlock = uint64(MaxNumber / PerBlock)

	// maxFileSize is the end of maxBlock.
	maxFileSize = 1 << 47

	// fileType is the type of the inode file's own record. No other record has it.
	fileType = 0x0100

	// In the inline bytes of the inode file's own record: its two totals.
	inodesAt    = inlineAt
	bytesAt     = inlineAt + 8
	totalsEndAt = inlineAt + 16
)

// FileRecord is the inode file's own record (ADR 0065 §3). Tree.Inline is zero.
// The zero FileRecord is an inode file without a block, from which a new
// filesystem starts. No fsinfo holds it.
//
// Inodes is the number of used records, and Bytes is the sum of their used. They
// only inform, so nothing may be allowed, refused or freed because of them.
type FileRecord struct {
	Tree          tree.Root
	Inodes, Bytes uint64
}

// DecodeFile returns the zero FileRecord and a *RecordError for a raw that breaks
// a rule of ADR 0065 §3. The first such rule is the one in the error. Before any
// rule it judges the version, and returns a *VersionError for one that this release
// does not know (ADR 0067 §3).
func DecodeFile(raw *Raw) (FileRecord, error) {
	if v := versionOf(raw); v != 0 {
		return FileRecord{}, &VersionError{File: true, Version: v}
	}
	be := binary.BigEndian
	r := FileRecord{
		Tree: tree.Root{
			Size:  be.Uint64(raw[sizeAt:]),
			Used:  be.Uint64(raw[usedAt:]),
			Depth: uint32(be.Uint16(raw[depthAt:])),
		},
		Inodes: be.Uint64(raw[inodesAt:]),
		Bytes:  be.Uint64(raw[bytesAt:]),
	}
	copy(r.Tree.Name[:], raw[rootAt:changeAt])
	if rule, err := brokenFileRule(raw, &r); rule != 0 {
		return FileRecord{}, &RecordError{Rule: rule, Err: err}
	}
	return r, nil
}

// brokenFileRule returns the first rule of ADR 0065 §3 that raw breaks, or 0. r is
// raw decoded, and of version 0. The error is that of CheckRoot, for RuleFileTree
// only.
func brokenFileRule(raw *Raw, r *FileRecord) (Rule, error) {
	size := r.Tree.Size
	switch {
	case binary.BigEndian.Uint16(raw[typeAt:]) != fileType:
		return RuleFileType, nil
	case !onlyZeros(raw[generationAt:typeAt]),
		!onlyZeros(raw[modeAt:sizeAt]),
		!onlyZeros(raw[atimeAt:depthAt]),
		!onlyZeros(raw[changeAt:inlineAt]),
		!onlyZeros(raw[totalsEndAt:]):
		// These are all bytes that DecodeFile has not read.
		return RuleFileZero, nil
	case size < blockSize || size > maxFileSize || size%blockSize != 0:
		return RuleFileSize, nil
	}
	if err := tree.InodeFileLayout().CheckRoot(r.Tree); err != nil {
		return RuleFileTree, err
	}
	switch {
	case r.Tree.Used == 0: // a hole, but record 1 is always used
		return RuleFileTree, nil
	case r.Inodes == 0 || r.Inodes > maxInodes(size):
		return RuleFileInodes, nil
	case r.Bytes > math.MaxInt64:
		return RuleFileBytes, nil
	}
	return 0, nil
}

// maxInodes is the largest number of used records in a file of size bytes. Record
// 0 is never used.
func maxInodes(size uint64) uint64 {
	return size/Size - 1
}

// Encode returns ErrInvalid and a zero Raw if DecodeFile of the result would not
// give r back. So it refuses the zero FileRecord, a Tree.Inline that is not zero,
// and a value that would be cut.
func (r FileRecord) Encode() (Raw, error) {
	var raw Raw
	be := binary.BigEndian
	be.PutUint16(raw[typeAt:], fileType)
	be.PutUint64(raw[sizeAt:], r.Tree.Size)
	be.PutUint64(raw[usedAt:], r.Tree.Used)
	be.PutUint16(raw[depthAt:], uint16(r.Tree.Depth))
	copy(raw[rootAt:changeAt], r.Tree.Name[:])
	be.PutUint64(raw[inodesAt:], r.Inodes)
	be.PutUint64(raw[bytesAt:], r.Bytes)
	// The error is not wrapped: it would match ErrDamaged, and the fault is not in
	// the bucket.
	if got, err := DecodeFile(&raw); err != nil || got != r {
		return Raw{}, ErrInvalid
	}
	return raw, nil
}

// isValid reports whether r can be an argument: the zero FileRecord, or one that
// an fsinfo can hold.
func (r FileRecord) isValid() bool {
	if r == (FileRecord{}) {
		return true
	}
	_, err := r.Encode()
	return err == nil
}

// Block is one block of the inode file.
type Block [PerBlock]Raw

// Free has a 1 for each record that is all zero. In block 0, record 0 has a 0,
// since 0 is no object. index is used for nothing else, and every value is
// allowed. It says only what the bytes say: a free record 1 is damage, and has a 1.
func (b *Block) Free(index uint64) Mask {
	var free Mask
	for i := range b {
		if b[i] == (Raw{}) && (i > 0 || index > 0) {
			free[i/64] |= 1 << (i % 64)
		}
	}
	return free
}

// File reads the inode file and prepares its changes. It is safe for concurrent
// use.
type File struct {
	blocks tree.Blocks
	trees  *tree.Trees // over blocks
	codec  Codec
}

// NewFile returns ErrInvalid for a nil b and for the zero Codec.
func NewFile(b tree.Blocks, c Codec) (*File, error) {
	if b == nil || c == (Codec{}) {
		return nil, ErrInvalid
	}
	trees, err := tree.New(b, tree.InodeFileLayout())
	if err != nil {
		return nil, ErrInvalid
	}
	return &File{blocks: b, trees: trees, codec: c}, nil
}

// Read returns record n of the file at. Past the end of the file it returns zeros
// and fetches nothing. It returns ErrInvalid for a number above MaxNumber, and for
// an at that Encode refuses and that is not the zero FileRecord.
//
// It judges no record, so a damaged or a newer one is returned as it is. An error of
// the tree is returned unchanged. After an error the Raw is zero.
func (f *File) Read(ctx context.Context, at FileRecord, n Number) (Raw, error) {
	// n is compared before it is multiplied, since the product can wrap.
	if n > MaxNumber || !at.isValid() {
		return Raw{}, ErrInvalid
	}
	off := uint64(n) * Size
	if off >= at.Tree.Size {
		return Raw{}, nil
	}
	var raw Raw
	if err := f.trees.ReadAt(ctx, at.Tree, []tree.Part{{Off: off, P: raw[:]}}); err != nil {
		return Raw{}, err
	}
	return raw, nil
}

// ReadBlock is Read for a whole block. It returns ErrInvalid for a block above that
// of MaxNumber. The caller owns the *Block, which is nil after an error.
func (f *File) ReadBlock(ctx context.Context, at FileRecord, index uint64) (*Block, error) {
	if index > maxBlock || !at.isValid() {
		return nil, ErrInvalid
	}
	b := new(Block)
	off := index * blockSize
	if off >= at.Tree.Size {
		return b, nil
	}
	// A part for each record saves a copy of the block. It is still one fetch.
	parts := make([]tree.Part, PerBlock)
	for i := range b {
		parts[i] = tree.Part{Off: off + uint64(i)*Size, P: b[i][:]}
	}
	if err := f.trees.ReadAt(ctx, at.Tree, parts); err != nil {
		return nil, err
	}
	return b, nil
}
