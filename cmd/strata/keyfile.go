package main

// The key file: how strata reads one, and how strata admin create makes one. No
// error here holds a byte of a key, and every buffer that held one is cleared.
//
// Spec: docs/adr/0062-client-side-encryption-derives-every-key-from-one-key-file-and-a-configuration-object-says-how-to-open-the-bucket.md §8, §10

import (
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"strconv"
	"syscall"

	"strata/internal/seal"
)

// keyFileLen is the exact length of a key file in bytes (ADR 0062 §8).
const keyFileLen = 32

var (
	errNoOwner       = errors.New("this system does not say who owns a file")
	errSomethingElse = errors.New("something else is there now")
)

// readKeyFile reads the key file at path (ADR 0062 §8). euid is the effective uid of
// strata. judge judges the 32 bytes, and must not keep them. nil accepts them all.
func readKeyFile(path string, euid uint32, judge func(key []byte) error) (*seal.Key, error) {
	f, err := openKeyFile(path)
	if err != nil {
		return nil, errKeyFileUnread(path, err)
	}
	defer f.Close()
	// The open file and not the path, so that nothing can change between the check
	// and the read.
	mode, owner, err := lookAtKeyFile(f)
	if err != nil {
		return nil, errKeyFileUnread(path, err)
	}
	if err := judgeKeyFile(path, mode, owner, euid); err != nil {
		return nil, err
	}

	// One byte more than a key, to see that a file is too long. A fixed buffer, since
	// one that grows leaves copies of the key behind.
	var buf [keyFileLen + 1]byte
	defer clear(buf[:])
	n, err := io.ReadFull(f, buf[:])
	switch {
	case err == nil:
		return nil, fmt.Errorf("the key file %s has more than 32 bytes, and a key file has exactly 32", strconv.QuoteToASCII(path))
	case err != io.EOF && err != io.ErrUnexpectedEOF:
		return nil, errKeyFileUnread(path, err)
	case n < keyFileLen:
		return nil, fmt.Errorf("the key file %s has %d bytes, and a key file has exactly 32", strconv.QuoteToASCII(path), n)
	}
	if judge != nil {
		if err := judge(buf[:keyFileLen]); err != nil {
			return nil, fmt.Errorf("the key file %s %w", strconv.QuoteToASCII(path), err)
		}
	}
	return seal.NewKey(buf[:keyFileLen])
}

// lookAtKeyFile returns what judgeKeyFile judges of the open file f.
func lookAtKeyFile(f *os.File) (mode fs.FileMode, owner uint32, err error) {
	info, err := f.Stat()
	if err != nil {
		return 0, 0, err
	}
	owner, err = fileOwner(info)
	return info.Mode(), owner, err
}

// judgeKeyFile is KF2 to KF4 of ADR 0062 §8. It is pure.
func judgeKeyFile(path string, mode fs.FileMode, owner, euid uint32) error {
	quoted := strconv.QuoteToASCII(path)
	switch {
	case !mode.IsRegular():
		return fmt.Errorf("the key file %s is not a regular file, and a key file must be one", quoted)
	case owner != euid && owner != 0:
		return fmt.Errorf("the key file %s belongs to uid %d; it must belong to uid %d, which strata runs as, or to root", quoted, owner, euid)
	case mode&0o077 != 0:
		return fmt.Errorf("the key file %s has mode %04o, and only its owner may have access; run chmod 600 %s", quoted, uint32(mode.Perm()), quoted)
	}
	return nil
}

// judgeNewKey is KF7 and KF8. Its error is their text from "holds" on.
//
// The first is what a failed write leaves, and the second is a passphrase or a key
// written in hex. A mount does not judge this, since only a creation can still take
// another key at no cost (ADR 0062 §8).
func judgeNewKey(key []byte) error {
	equal, text := true, true
	for _, b := range key {
		if b != key[0] {
			equal = false
		}
		if (b < 0x20 || b > 0x7e) && b != '\t' && b != '\n' && b != '\r' {
			text = false
		}
	}
	switch {
	case equal:
		return errors.New("holds 32 equal bytes; a key is 32 random bytes")
	case text:
		return errors.New("holds only text; a key is 32 random bytes")
	}
	return nil
}

// makeKeyFile makes a key file at path with a new key (ADR 0062 §8), or leaves nothing
// of its own there, as far as it can.
func makeKeyFile(path string, env createEnv) (*seal.Key, error) {
	quoted := strconv.QuoteToASCII(path)
	// The exclusive open is the only check of what is at path, since anything can
	// change between a check and an open.
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	switch {
	// EISDIR is what "." and ".." give, which are there too.
	case errors.Is(err, fs.ErrExist), errors.Is(err, syscall.EISDIR):
		return nil, fmt.Errorf("something is already at %s, so no key file was made; to use a key file that is there, leave out --generate-key", quoted)
	case err != nil:
		return nil, fmt.Errorf("the key file %s could not be made: %w", quoted, pathReason(err))
	}
	// Open until the end, also while removeKeyFile compares: a file system can give the
	// inode number of a file that is closed and gone to the next one. What a close could
	// still report, the sync has reported.
	defer f.Close()

	key, err := fillKeyFile(f, path, env)
	if err == nil {
		return key, nil
	}
	if removeErr := removeKeyFile(f, path); removeErr != nil {
		return nil, fmt.Errorf("the key file %s could not be made, and a part of it can still be there; if it is, delete it before the next try: %w; %w",
			quoted, pathReason(err), pathReason(removeErr))
	}
	return nil, fmt.Errorf("the key file %s could not be made, and what was there of it was removed: %w", quoted, pathReason(err))
}

// fillKeyFile writes a new key to f, which is the new file at path, and returns the key
// once the file and its directory are synced.
func fillKeyFile(f *os.File, path string, env createEnv) (*seal.Key, error) {
	// A umask can have taken bits away.
	if err := f.Chmod(0o600); err != nil {
		return nil, err
	}
	// Some file systems do not keep an owner or a mode, and readKeyFile would refuse the
	// file at the next mount.
	mode, owner, err := lookAtKeyFile(f)
	if err != nil {
		return nil, err
	}
	if err := judgeKeyFile(path, mode, owner, uint32(os.Geteuid())); err != nil {
		return nil, err
	}

	var buf [keyFileLen]byte
	defer clear(buf[:])
	if _, err := rand.Read(buf[:]); err != nil {
		return nil, err
	}
	n, err := env.write(f, buf[:])
	if err == nil && n < len(buf) {
		err = io.ErrShortWrite
	}
	if err != nil {
		return nil, err
	}
	if err := env.sync(f); err != nil {
		return nil, err
	}
	dir, err := os.Open(parentDir(path))
	if err != nil {
		return nil, err
	}
	defer dir.Close()
	if err := env.sync(dir); err != nil {
		return nil, err
	}
	// Last, so that no failure leaves a Key to destroy.
	return seal.NewKey(buf[:])
}

// removeKeyFile removes path if it is still the open file f, and nothing else. nil says
// that it was removed.
func removeKeyFile(f *os.File, path string) error {
	made, err := f.Stat()
	if err != nil {
		return err
	}
	there, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !os.SameFile(made, there) {
		return errSomethingElse
	}
	return os.Remove(path)
}

// errKeyFileUnread is KF1. It matches the system's error.
func errKeyFileUnread(path string, err error) error {
	return fmt.Errorf("the key file %s cannot be read: %w", strconv.QuoteToASCII(path), pathReason(err))
}

// pathReason returns what a *fs.PathError wraps, since the texts here name the path
// themselves, and any other error as it is.
func pathReason(err error) error {
	// Not errors.As, which would drop the text of an error around the PathError.
	if p, ok := err.(*fs.PathError); ok {
		return p.Err
	}
	return err
}

// parentDir returns path up to and with its last separator, or "." if it has none. It
// shortens nothing, since link/.. is not the directory that holds link. It is pure.
func parentDir(path string) string {
	for i := len(path); i > 0; i-- {
		if os.IsPathSeparator(path[i-1]) {
			return path[:i]
		}
	}
	return "."
}
