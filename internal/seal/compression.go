package seal

import (
	"errors"
	"fmt"
	"strconv"
)

// The forms. Every stored body of a block begins with one byte that says how the
// rest holds the plaintext (ADR 0073 §3).
const (
	formAsIs    = 0 // the plaintext as it is
	formDeflate = 1 // the plaintext compressed with deflate
)

// formLen is the length in bytes of the form at the front of a body.
const formLen = 1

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

// openForm judges the form of body, which is within MaxBody of the valid kind k, and
// returns the plaintext if the form is one that this release reads. asIs opens what
// follows the form byte as form 0 (ADR 0073 §5, §18).
//
// A form that is not known may be only a wrong first byte. No later form may have a
// rest that is sound as form 0, so a rest that asIs accepts shows damage. Its
// plaintext is dropped all the same: a damaged body gives nothing. Any other rest is
// called newer. Form 1 is one of these until this release can read it, but in a
// filesystem that does not compress no release writes it, so there it is damage.
func openForm(k Kind, c Compression, body []byte, asIs func(rest []byte) ([]byte, error)) ([]byte, error) {
	if len(body) < formLen {
		return nil, fmt.Errorf("a block of kind %s is too short: %w", k, ErrCorrupt)
	}
	form, rest := body[0], body[formLen:]
	if form == formAsIs {
		return asIs(rest)
	}
	if form == formDeflate && c != CompressionDeflate {
		return nil, fmt.Errorf("a block of kind %s is compressed, and this filesystem does not compress: %w", k, ErrCorrupt)
	}
	_, err := asIs(rest)
	if err == nil {
		return nil, fmt.Errorf("a block of kind %s has a wrong first byte: %w", k, ErrCorrupt)
	}
	if errors.Is(err, ErrCorrupt) {
		return nil, &FormError{Kind: k, Form: form}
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
