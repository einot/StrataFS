// Package seal turns plaintext into the bytes that the bucket stores, and back.
// It holds the kinds and names of blocks, the configuration object that says how
// a filesystem is opened, the envelope of fsinfo, the key of an encrypted
// filesystem, and two sealers: one for a filesystem that is encrypted, and one
// for a filesystem that is not.
//
// It does no I/O and logs nothing. A Sealer comes only from a function that asks
// policy.OpenFilesystem first, so no block is read or written without that
// decision.
//
// Nothing that holds key material prints it. It is kept behind a function, where
// fmt cannot follow, and no function takes or returns it by value.
//
// An error says whose fault it is. ErrNoKey and ErrKeySpent are about the key
// that the caller gave. One that matches another exported error of this package
// is about bytes that somebody stored, or about a want that is not the
// plaintext's name. Any other wrong argument is the caller's fault and matches
// none of them, so that a block is never marked as damaged for it. Nor does a
// failure of Go's cryptography match one. No error repeats a byte of what it was
// given, except that a *BlockVersionError holds the block version, which is the first
// byte of a body and is never secret. Every error comes with the zero value.
//
// Spec: docs/adr/0062-client-side-encryption-derives-every-key-from-one-key-file-and-a-configuration-object-says-how-to-open-the-bucket.md §2, §3, §4, §5, §6, §8, §10, §12, §13;
// docs/adr/0063-the-block-layer-checks-every-fetch-bounds-what-it-holds-and-decides-every-upload.md §1, §2, §3, §4;
// docs/adr/0066-a-directory-is-sorted-by-a-keyed-hash-and-cut-by-halving-so-equal-entries-give-an-equal-tree.md §1;
// docs/adr/0073-a-block-is-compressed-before-it-is-encrypted-and-each-body-says-how-it-is-stored.md §3, §5;
// docs/adr/0014-state-machines-are-tables-and-permission-checks-are-policies.md §2, §3
package seal

import (
	"encoding/binary"
	"errors"
	"fmt"
	"strconv"
)

// formatVersion is the one bucket format that this package reads and writes.
const formatVersion = 3

// maxMetadata is the largest plaintext of a block that is not data, in bytes
// (ADR 0062 §12).
const maxMetadata = 65536

// Kind is what a block holds. The zero Kind is not valid (ADR 0062 §3, §13).
type Kind uint8

const (
	KindData Kind = iota + 1
	KindIndirect
	KindInodeFile
	KindDirent
)

// Valid reports whether k is one of the four kinds (ADR 0062 §13).
func (k Kind) Valid() bool {
	return k >= KindData && k <= KindDirent
}

// String is the kind's word, and "kind(N)" for a kind that is not valid (ADR
// 0062 §13).
func (k Kind) String() string {
	switch k {
	case KindData:
		return "data"
	case KindIndirect:
		return "indirect"
	case KindInodeFile:
		return "inode-file"
	case KindDirent:
		return "dirent"
	}
	return "kind(" + strconv.FormatUint(uint64(k), 10) + ")"
}

// Prefix is what the object key of a block of this kind begins with. It is empty
// for a kind that is not valid (ADR 0062 §3, §13).
func (k Kind) Prefix() string {
	switch k {
	case KindData:
		return "b/"
	case KindIndirect, KindInodeFile, KindDirent:
		return "m/"
	}
	return ""
}

// Name identifies a block. A reference holds it. 32 zero bytes stand for a hole
// and name no block (ADR 0062 §3, §13).
type Name [32]byte

// Sealer turns plaintext into stored bytes and back, for one filesystem. It is
// immutable and safe for concurrent use, and it prints a fixed text (ADR 0062
// §13).
type Sealer interface {
	// Config returns what the verified configuration object says.
	Config() Config

	// Name returns the name of plaintext as kind k.
	Name(k Kind, plaintext []byte) (Name, error)

	// Seal returns the stored body of plaintext as kind k. It names its own
	// copy of plaintext, and refuses if that name is not want.
	Seal(k Kind, plaintext []byte, want Name) ([]byte, error)

	// Open returns the plaintext of body, which was fetched as name. It does
	// not change body. The result is new memory that shares nothing with body,
	// in both modes (ADR 0073 §10).
	Open(k Kind, name Name, body []byte) ([]byte, error)

	// MaxBody is the largest stored body of kind k, and 0 if k is not valid. It
	// is above the limit of a plaintext, since it counts the block version, and
	// the tag of an encrypted body (ADR 0073 §3).
	MaxBody(k Kind) int64

	// SealFsinfo and OpenFsinfo convert between a payload and the fsinfo object.
	// Neither result shares memory with the argument.
	SealFsinfo(payload []byte) ([]byte, error)
	OpenFsinfo(object []byte) ([]byte, error)

	// DirHash is the hash of a name in a directory, from 1 to 2^56-1 (ADR 0066
	// §1). It accepts every string.
	DirHash(name string) uint64
}

// ErrCorrupt is wrapped by the error of Open and OpenFsinfo for bytes that this
// filesystem did not seal, or did not seal under that kind and name. An fsinfo of
// another format gives UnknownFormatError instead (ADR 0062 §13).
var ErrCorrupt = errors.New("the stored bytes are damaged or altered")

// ErrNewer is wrapped by every error for a version of a stored structure that this
// release does not know. It is not damage: no such error matches ErrCorrupt, or an
// error for damage of another package (ADR 0067 §3).
var ErrNewer = errors.New("a version that this release of strata does not know")

// BlockVersionError is the error of Open for a body with a block version that this release does
// not know. It is returned as a pointer. It wraps ErrNewer, and does not match ErrCorrupt (ADR 0073 §5).
type BlockVersionError struct {
	Kind    Kind
	Version byte // the first byte of the body, and never a version that this release knows
}

// Error names the kind and the block version (ADR 0073 §5).
func (e *BlockVersionError) Error() string {
	return fmt.Sprintf("a block of kind %s has block version %d: %v", e.Kind, e.Version, ErrNewer)
}

// Unwrap returns ErrNewer.
func (e *BlockVersionError) Unwrap() error {
	return ErrNewer
}

// ErrOtherConfig is wrapped, beside ErrCorrupt, by the error of OpenFsinfo when
// the encryption, id or config of the header is not the configuration object's
// (ADR 0062 §5, §13).
var ErrOtherConfig = errors.New("fsinfo belongs to another configuration object, or its header is damaged")

// ErrConfigDamaged is wrapped by the error for a configuration object that does
// not decode, or whose plain check does not match (ADR 0062 §6, §13).
var ErrConfigDamaged = errors.New("strata-config is damaged")

// ErrNameMismatch is wrapped by the error of Seal when the name of its copy of
// the plaintext is not want. Seal then returns no body (ADR 0063 §2).
var ErrNameMismatch = errors.New("the plaintext does not have the name it was given")

// UnknownFormatError is the error for a configuration object or an fsinfo of
// another format. It is returned as a pointer, and matches neither ErrCorrupt
// nor ErrConfigDamaged (ADR 0062 §13).
type UnknownFormatError struct{ Format uint64 }

// Error names the format. It also says that the object may have been altered,
// since the format is read before anything is verified (ADR 0062 §6, §13).
func (e *UnknownFormatError) Error() string {
	return fmt.Sprintf("it says bucket format %d, and this build reads only format %d; nothing in it is verified yet, so it may also have been altered", e.Format, formatVersion)
}

// checkKind refuses a kind that is not valid, as a fault of the caller.
func checkKind(k Kind) error {
	if !k.Valid() {
		return fmt.Errorf("seal: %s is not a kind of block", k)
	}
	return nil
}

// checkPlaintext refuses a kind that is not valid, and then a plaintext above
// limit, as faults of the caller. The length is an int64 because max-chunk does
// not fit an int on a 32-bit platform.
func checkPlaintext(k Kind, length, limit int64) error {
	if err := checkKind(k); err != nil {
		return err
	}
	if length > limit {
		return fmt.Errorf("seal: a plaintext of %d bytes is above the limit of %d for kind %s", length, limit, k)
	}
	return nil
}

// maxPlaintext is the largest plaintext of kind k in bytes, whatever the mode,
// and 0 if k is not valid (ADR 0062 §12).
func maxPlaintext(k Kind, c Config) int64 {
	switch k {
	case KindData:
		return int64(c.MaxChunk)
	case KindIndirect, KindInodeFile, KindDirent:
		return maxMetadata
	}
	return 0
}

// dirHash is the hash of a name whose HMAC is digest: the first 7 bytes,
// big-endian. 0 becomes 1, so that the cookies 0, 1 and 2 are never those of a
// real entry (ADR 0066 §1).
func dirHash(digest [32]byte) uint64 {
	return max(binary.BigEndian.Uint64(digest[:8])>>8, 1)
}
