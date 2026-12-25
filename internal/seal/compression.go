package seal

import (
	"fmt"
	"strconv"
)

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
