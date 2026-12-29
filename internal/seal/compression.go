package seal

import (
	"errors"
	"fmt"
	"strconv"
)

// The block versions. Every stored body of a block begins with one byte that says how
// the rest holds the plaintext (ADR 0073 §3).
const (
	versionRegular   = 0 // the plaintext as it is, in a filesystem that is not encrypted
	versionEncrypted = 1 // the ciphertext of the plaintext, and the tag
)

// versionLen is the length in bytes of the block version at the front of a body.
const versionLen = 1

// The two words of the compression line. They say whether a filesystem compresses,
// and not by which method: a later method comes with a new level of the filesystem,
// and never with a new word (ADR 0073 §7).
const (
	wordUncompressed = "none"
	wordDeflate      = "deflate"
)

// Compression is how a filesystem compresses its blocks. The zero Compression is
// not valid, so that a value that was forgotten is refused (ADR 0073 §14).
type Compression uint8

const (
	CompressionNone    Compression = iota + 1 // "none"
	CompressionDeflate                        // "deflate"
)

// Valid reports whether c is one of the two values (ADR 0073 §14).
func (c Compression) Valid() bool {
	return c == CompressionNone || c == CompressionDeflate
}

// String is the word of the line, and "compression(N)" for a value that is not
// valid (ADR 0073 §14).
func (c Compression) String() string {
	switch c {
	case CompressionNone:
		return wordUncompressed
	case CompressionDeflate:
		return wordDeflate
	}
	return "compression(" + strconv.FormatUint(uint64(c), 10) + ")"
}

// CompressFault names a block that Seal could not compress correctly (ADR 0073 §9).
type CompressFault struct {
	Kind Kind
	Name Name
}

// checkCompression refuses a value that is not valid, as a fault of the caller.
func checkCompression(c Compression) error {
	if !c.Valid() {
		return fmt.Errorf("seal: %s is not a compression", c)
	}
	return nil
}

// openBody judges the block version of body, which is within MaxBody of the valid kind
// k, and returns the plaintext if the version is own. That is the one version that this
// filesystem can hold: versionRegular or versionEncrypted. open opens what follows the
// version byte as own (ADR 0073 §5, §18).
//
// The configuration object gives own, and never the body: no key protects the byte, so
// whoever can write the bucket could otherwise put a regular block into an encrypted
// filesystem. The other known version is refused before anything after the byte is
// read, even if its name would be right.
//
// A version that is not known may be only a wrong first byte. No later version may have
// a rest that is sound as an earlier one, so a rest that open accepts shows damage. Its
// plaintext is dropped all the same: a damaged body gives nothing. Any other rest is
// called newer.
func openBody(k Kind, own byte, body []byte, open func(rest []byte) ([]byte, error)) ([]byte, error) {
	if len(body) < versionLen {
		return nil, fmt.Errorf("a block of kind %s is too short: %w", k, ErrCorrupt)
	}
	version, rest := body[0], body[versionLen:]
	switch version {
	case own:
		return open(rest)
	case versionRegular:
		return nil, fmt.Errorf("a block of kind %s is not encrypted, and this filesystem is: %w", k, ErrCorrupt)
	case versionEncrypted:
		return nil, fmt.Errorf("a block of kind %s is encrypted, and this filesystem is not: %w", k, ErrCorrupt)
	}
	_, err := open(rest)
	if err == nil {
		return nil, fmt.Errorf("a block of kind %s has a wrong first byte: %w", k, ErrCorrupt)
	}
	if errors.Is(err, ErrCorrupt) {
		return nil, &BlockVersionError{Kind: k, Version: version}
	}
	// Go refused to derive a key or to make a cipher, which says nothing of the body.
	return nil, err
}

// parseCompression reads the word of the compression line. No correct release writes
// another word, at any level, so its caller calls one damage (ADR 0073 §7).
func parseCompression(word []byte) (Compression, bool) {
	switch string(word) {
	case wordUncompressed:
		return CompressionNone, true
	case wordDeflate:
		return CompressionDeflate, true
	}
	return 0, false
}
