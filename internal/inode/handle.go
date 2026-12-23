package inode

import (
	"crypto/rand"
	"encoding/binary"

	"strata/internal/vfs"
)

// The bytes of a handle (ADR 0065 §5). They are a promise to clients that hold a
// mount: another form 1 would make every open mount stale.
const (
	handleForm = 1

	handleNumberAt     = 1
	handleGenerationAt = 9
	handleLen          = 17
)

// NewGeneration returns the generation of a new object: 64 random bits, and never
// 0. It is all that tells two objects with one number apart, so it is not taken
// from anything that a crash or a rewind takes back (ADR 0065 §4). If the random
// source fails, the program ends.
func NewGeneration() uint64 {
	return drawGeneration(func(b []byte) {
		// It never returns an error: it ends the program instead.
		_, _ = rand.Read(b)
	})
}

// drawGeneration is NewGeneration with the random source as an argument. fill
// must fill the whole slice.
func drawGeneration(fill func([]byte)) uint64 {
	for {
		var b [8]byte
		fill(b[:])
		if g := binary.BigEndian.Uint64(b[:]); g != 0 {
			return g
		}
	}
}

// EncodeHandle returns the handle of the object with this number and generation.
func EncodeHandle(n Number, generation uint64) vfs.Handle {
	h := make(vfs.Handle, handleLen)
	h[0] = handleForm
	binary.BigEndian.PutUint64(h[handleNumberAt:], uint64(n))
	binary.BigEndian.PutUint64(h[handleGenerationAt:], generation)
	return h
}

// DecodeHandle returns what h names. ok is false if h has another length or
// another form than a handle of this release, which is vfs.ErrBadHandle for the
// caller.
//
// It accepts every number, also 0 and those above MaxNumber. The caller must
// compare the number before it uses it, and answers vfs.ErrStale (ADR 0065 §5).
func DecodeHandle(h vfs.Handle) (n Number, generation uint64, ok bool) {
	if len(h) != handleLen || h[0] != handleForm {
		return 0, 0, false
	}
	n = Number(binary.BigEndian.Uint64(h[handleNumberAt:]))
	return n, binary.BigEndian.Uint64(h[handleGenerationAt:]), true
}
