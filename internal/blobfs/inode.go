// Package blobfs implements a filesystem stored in a single S3 bucket.
//
// The bucket holds two kinds of object. File contents are split into chunks
// named by the SHA-256 of their bytes, under the "chunks/" prefix; because a
// chunk's key is its content, writing the same bytes twice stores them once,
// and a modified chunk necessarily lands at a new key rather than overwriting
// the old one. The namespace -- inodes, directory entries and the chunk lists
// that reassemble files -- is serialized into immutable snapshot objects.
//
// Exactly one object in the bucket is ever mutated: a small root pointer,
// replaced by a conditional write. That single atomic swap is what advances
// the filesystem from one self-consistent state to the next, following the
// consistency-point design in the WAFL paper.
package blobfs

import (
	"time"

	"strata/internal/vfs"
)

// rootInodeID is the inode number of the filesystem root. NFS clients treat
// fileid 0 as invalid, so numbering starts at 1.
const rootInodeID = 1

// chunkRef points at one chunk of a file's contents.
//
// A ref with an empty Hash is a hole: Size zero bytes that were never written
// and are not stored anywhere. Sparse files therefore cost nothing.
type chunkRef struct {
	Hash string `json:"h,omitempty"`
	Size uint32 `json:"s"`
}

func (c chunkRef) isHole() bool { return c.Hash == "" }

// inode is one file, directory or symlink.
//
// Directories store their entries inline. That is a deliberate PoC
// simplification: it keeps a directory's contents atomic with the rest of the
// snapshot, at the cost of scaling to directories of millions of entries.
type inode struct {
	ID    uint64       `json:"id"`
	Gen   uint64       `json:"gen"`
	Type  vfs.FileType `json:"t"`
	Mode  uint32       `json:"m"`
	UID   uint32       `json:"u"`
	GID   uint32       `json:"g"`
	NLink uint32       `json:"n"`
	Size  uint64       `json:"sz"`

	ATimeNS int64 `json:"at"`
	MTimeNS int64 `json:"mt"`
	CTimeNS int64 `json:"ct"`

	// Entries maps a name to an inode ID. Only set for directories.
	Entries map[string]uint64 `json:"e,omitempty"`
	// Parent lets us answer ".." and detect rename-into-own-subtree.
	Parent uint64 `json:"p,omitempty"`

	// Chunks is the ordered chunk list of a regular file. Chunk i covers
	// logical bytes [i*chunkSize, i*chunkSize+len).
	Chunks []chunkRef `json:"c,omitempty"`

	// Target is the link contents of a symlink.
	Target string `json:"lt,omitempty"`

	// CreateVerf is the EXCLUSIVE create verifier of #7, as sixteen lowercase
	// hexadecimal digits, or "" for none. It is a string so that the all-zero
	// verifier stays distinct from an absent one. Only a regular file carries
	// one, and decodeSnapshot refuses any other shape. Format 2 defines it now
	// so that #7 adds no format version. CreateExclusive sets it, and the first
	// SetAttr that applies anything or Write of at least one byte clears it
	// (ADR 0041 §2, §3).
	//
	// Spec: docs/adr/0038-a-snapshots-key-names-its-digest-and-a-mount-verifies-what-it-loads.md §1, §9; docs/adr/0041-an-exclusive-create-stores-its-verifier-with-the-file.md §2, §3
	CreateVerf string `json:"cv,omitempty"`
}

func (n *inode) isDir() bool  { return n.Type == vfs.TypeDir }
func (n *inode) isFile() bool { return n.Type == vfs.TypeReg }
func (n *inode) isLink() bool { return n.Type == vfs.TypeLnk }

func (n *inode) atime() time.Time { return time.Unix(0, n.ATimeNS) }
func (n *inode) mtime() time.Time { return time.Unix(0, n.MTimeNS) }
func (n *inode) ctime() time.Time { return time.Unix(0, n.CTimeNS) }

func (n *inode) touchM(t time.Time) { n.MTimeNS = t.UnixNano(); n.CTimeNS = n.MTimeNS }
func (n *inode) touchC(t time.Time) { n.CTimeNS = t.UnixNano() }
func (n *inode) touchA(t time.Time) { n.ATimeNS = t.UnixNano() }

// used reports the bytes actually stored for this inode, which for a sparse
// file is less than its size.
func (n *inode) used() uint64 {
	var total uint64
	for _, c := range n.Chunks {
		if !c.isHole() {
			total += uint64(c.Size)
		}
	}
	return total
}

// attr renders the inode as NFS attributes.
func (n *inode) attr(fsid uint64) vfs.Attr {
	return vfs.Attr{
		Type:   n.Type,
		Mode:   n.Mode & 0o7777,
		NLink:  n.NLink,
		UID:    n.UID,
		GID:    n.GID,
		Size:   n.Size,
		Used:   n.used(),
		FSID:   fsid,
		FileID: n.ID,
		ATime:  n.atime(),
		MTime:  n.mtime(),
		CTime:  n.ctime(),
	}
}

// snapshot is the serialized form of the entire namespace, stored as one
// gzipped JSON object in the bucket.
//
// Writing the whole namespace on every commit is the PoC's main scaling limit
// and its main simplicity win: a snapshot is self-contained, so a reader needs
// exactly one GET to have a consistent view, and there is no log to replay.
//
// Spec: docs/adr/0038-a-snapshots-key-names-its-digest-and-a-mount-verifies-what-it-loads.md §1
type snapshot struct {
	Version   int               `json:"version"`
	Epoch     uint64            `json:"epoch"`
	NextIno   uint64            `json:"next_ino"`
	ChunkSize uint32            `json:"chunk_size"`
	Inodes    map[uint64]*inode `json:"inodes"`
	CreatedNS int64             `json:"created"`
	// FSID is the filesystem id, equal to the root pointer's, so that the
	// snapshot the key's digest authenticates vouches for the fsid a mount
	// serves. A format-1 snapshot has none, and decodes it as 0.
	FSID uint64 `json:"fsid"`
}

// rootPointer is the tiny object whose atomic replacement commits a snapshot.
// It is the only mutable object in the bucket.
type rootPointer struct {
	Version   int    `json:"version"`
	Epoch     uint64 `json:"epoch"`
	Snapshot  string `json:"snapshot"`
	FSID      uint64 `json:"fsid"`
	WrittenNS int64  `json:"written"`
	// Writer identifies the mount that last committed, purely for diagnostics.
	Writer string `json:"writer,omitempty"`
}

const (
	// rootKey is the metadata object that is compare-and-swapped to commit.
	rootKey = "root"
	// snapshotPrefix is where committed namespace snapshots accumulate.
	snapshotPrefix = "snapshots/"
	// chunkPrefix is where content-addressed file data lives.
	chunkPrefix = "chunks/"

	// snapshotVersion is the format this build writes. It also reads format
	// 1, as ADR 0038 §4 says.
	snapshotVersion = 2
)
