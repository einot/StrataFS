package policy

import (
	"errors"

	"strata/internal/vfs"
)

// Protection is what a configuration object says of its filesystem. The zero
// value is none of them, and OpenFilesystem refuses it.
type Protection uint8

const (
	ProtectionNone  Protection = iota + 1 // not encrypted
	ProtectionKeyed                       // encrypted under a key file
)

var (
	ErrKeyMissing  = errors.New("the filesystem is encrypted, and no key was given")
	ErrKeyNotUsed  = errors.New("a key was given, and the filesystem is not encrypted; if it was created encrypted, its bucket was altered, so do not mount it without --key-file")
	ErrKeyMismatch = errors.New("the key is not this filesystem's key, or its configuration object was altered")
)

// OpenFilesystem decides whether an operator may open a filesystem: given says
// that a key file was given, and verified that the configuration object's check
// matches under it.
//
// A key for a filesystem that is not encrypted is refused rather than ignored:
// whoever can write the bucket could otherwise swap in a plain configuration
// object, and the operator's plaintext would follow. A Protection with no row
// fails closed with vfs.ErrServerFault, since it is a fault in the code that
// asked rather than a judgement of the operator.
//
// Spec: docs/adr/0062-client-side-encryption-derives-every-key-from-one-key-file-and-a-configuration-object-says-how-to-open-the-bucket.md §10
func OpenFilesystem(p Protection, given, verified bool) error {
	switch p {
	case ProtectionNone:
		if given {
			return ErrKeyNotUsed
		}
		return nil
	case ProtectionKeyed:
		if !given {
			return ErrKeyMissing
		}
		if !verified {
			return ErrKeyMismatch
		}
		return nil
	}
	return vfs.ErrServerFault
}
