package volume

// The start block: the first block of an inode file, which a creation stores before
// fsinfo. A creation that was interrupted leaves it in the bucket, and no filesystem that
// somebody used has only such blocks.
//
// Spec: docs/adr/0067-a-filesystem-has-a-level-that-only-rises-and-strata-create-writes-fsinfo-last.md §6, §12

import (
	"strata/internal/block"
	"strata/internal/dir"
	"strata/internal/inode"
	"strata/internal/seal"
	"strata/internal/tree"
)

const (
	// startBlockLen is the length of a block of the inode file.
	startBlockLen = inode.Size * inode.PerBlock

	// rootRecordAt is where record 1 begins in it.
	rootRecordAt = inode.Size * int(inode.Root)
)

// firstBlock builds the first block of a new inode file, which holds root as record 1 and
// nothing else. It stores nothing.
func firstBlock(b tree.Blocks, c inode.Codec, root inode.Record) (block.Ref, []byte, inode.FileRecord, error) {
	raw, err := c.Allocate(inode.Root, &inode.Raw{}, root)
	if err != nil {
		return block.Ref{}, nil, inode.FileRecord{}, err
	}
	plaintext := make([]byte, startBlockLen)
	copy(plaintext[rootRecordAt:], raw[:])
	ref, err := b.Name(seal.KindInodeFile, plaintext)
	if err != nil {
		return block.Ref{}, nil, inode.FileRecord{}, err
	}
	file := inode.FileRecord{
		Tree:   tree.Root{Size: startBlockLen, Used: startBlockLen, Name: ref.Name},
		Inodes: 1,
	}
	return ref, plaintext, file, nil
}

// isStartBlock reports whether plaintext is a block that an interrupted creation leaves.
func isStartBlock(c inode.Codec, plaintext []byte) bool {
	if len(plaintext) != startBlockLen {
		return false
	}
	raw := inode.Raw(plaintext[rootRecordAt : rootRecordAt+inode.Size])
	// Judge refuses a record 1 that is no directory.
	state, root, err := c.Judge(inode.Root, &raw)
	if err != nil || state != inode.StateUsed || root.Change != 1 || root.Dir != (dir.Root{}) {
		return false
	}
	for i, v := range plaintext {
		if v != 0 && i/inode.Size != int(inode.Root) {
			return false
		}
	}
	return true
}
