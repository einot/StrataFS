// Package change holds the changes that no consistency point has stored yet, in
// two sets: the live one, which each step changes, and the sealed one, which a
// point is storing. It also holds the old blocks that the points will need, the
// stored root, and what gives out inode numbers. A step can change the records of
// objects, the data of files and symlinks, and the names in directories, and can ask
// whether one directory lies below another. internal/point makes the changes, and
// internal/bucketfs reads through the views.
//
// A step is a function that runs several times. Look runs it to find out what it
// needs. The caller fetches that, and Apply runs it one last time and makes the
// change. Each run works on notes of its own, so a run that fails changes no set. Only
// what it learned about inode numbers stays, and in the Need of its call which old
// blocks of directories are sound and how far IsBelow has walked.
//
// The package does no input or output, starts no goroutine and logs nothing. Which
// set has a change or holds a block is the place of the change and no field, so
// there is no internal/fsm table here: exemption E22 (docs/adr/exemptions.md) covers
// the sets. E26 covers which numbers a creation may not get. E27 covers what the
// package has found out so far: the walk of IsBelow, what a run has asked, the marks of
// a held block, and a judgement of LetGo that failed.
//
// The locks, in the order in which they are taken: a place among the 8 first looks,
// the gate, and then either the lock of the held blocks of one set or that of the
// numbers. Under that of the numbers nothing takes the gate. Config.Charged and
// Room.Spend run under the gate, so they may take only a leaf lock.
//
// Spec: docs/adr/0068-a-call-that-must-be-durable-waits-for-a-consistency-point-that-it-shares.md §1, §2, §3, §5, §8, §13
package change

import (
	"errors"

	"strata/internal/dir"
	"strata/internal/inode"
	"strata/internal/tree"
)

var (
	ErrAgain   = errors.New("something is missing for this step")   // get what Need.Refs names, and look again
	ErrRoom    = errors.New("the step needs more room than it has") // Need.Charge says how much
	ErrInvalid = errors.New("invalid argument")
)

const (
	// kib is what the bookkeeping of one thing is charged, and the least capacity of
	// a buffer.
	kib = 1024

	// recordCharge is what one object with a change is charged: its attributes in the set, and what the point makes of them (§8). Its names, chunks and blocks come on top.
	recordCharge = kib + 512

	// inodeBlock is the length of a block of the inode file.
	inodeBlock = inode.Size * inode.PerBlock

	// firstLooks is how many first looks compute at once (§8).
	firstLooks = 8

	// mostAvoided is how many numbers Avoid can list (§13).
	mostAvoided = 65536
)

// Config is what New needs.
type Config struct {
	MaxChunk uint32
	Hasher   dir.Hasher
	Charged  func(live, sealed int64) // Budget.Set. Called in each exclusive hold that changes the charge, but for that of Apply
}

// Room is what Apply needs of a *budget.Room.
type Room interface {
	Size() int64
	Spend(live, sealed int64)
}

// New makes two empty sets on a stored root. counter is that of ADR 0065 §8.
//
// It returns ErrInvalid for a nil Hasher, a MaxChunk that no layout has, and a root
// that is neither zero nor one that an fsinfo can hold. A nil Charged stands for
// none.
//
// TLA+: docs/tla/ConsistencyPoint.tla Init
// TLA+: docs/tla/TreeData.tla Init
func New(c Config, root inode.FileRecord, counter uint64) (*Sets, error) {
	layout, err := tree.DataLayout(c.MaxChunk)
	if err != nil || c.Hasher == nil || !isRoot(root) {
		return nil, ErrInvalid
	}
	codec, err := inode.NewCodec(layout)
	if err != nil {
		return nil, ErrInvalid
	}
	// Missing asks its caller for each block, so these three never fetch.
	dataTrees, err := tree.New(heldOnly(nil), layout)
	if err != nil {
		return nil, ErrInvalid
	}
	inodeTrees, err := tree.New(heldOnly(nil), tree.InodeFileLayout())
	if err != nil {
		return nil, ErrInvalid
	}
	dirs, err := dir.New(heldOnly(nil), c.Hasher)
	if err != nil {
		return nil, ErrInvalid
	}
	// The zero root has no block, but no placer can end before block 0.
	end := max(inode.Number(root.Tree.Size/inode.Size), inode.PerBlock)
	numbers, err := newNumbers(end, mostAvoided)
	if err != nil {
		return nil, ErrInvalid
	}
	return &Sets{
		slot:       uint64(c.MaxChunk),
		layout:     layout,
		codec:      codec,
		hasher:     c.Hasher,
		dataTrees:  dataTrees,
		inodeTrees: inodeTrees,
		dirs:       dirs,
		charged:    c.Charged,
		places:     make(chan struct{}, firstLooks),
		numbers:    numbers,
		live:       newSet(1),
		root:       root,
		counter:    counter,
	}, nil
}

// isRoot reports whether r can be a stored root: the zero FileRecord, or one that an
// fsinfo can hold.
func isRoot(r inode.FileRecord) bool {
	if r == (inode.FileRecord{}) {
		return true
	}
	_, err := r.Encode()
	return err == nil
}
