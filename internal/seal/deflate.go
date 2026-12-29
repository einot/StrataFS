package seal

import (
	"bytes"
	"compress/flate"
	"errors"
	"io"
	"sync"
)

// The coders of a compressed body: raw deflate, as RFC 1951 defines it. In a plain
// filesystem the decoder is reached by bytes that somebody else chose, so it is bounded
// by what the caller expects, and never by what the stream says (ADR 0073 §5).

// deflateFunc writes to w a raw deflate stream that gives p.
type deflateFunc func(w io.Writer, p []byte) error

// encoders holds *flate.Writer values at rest. None of them holds a caller's writer.
var encoders = sync.Pool{New: func() any {
	// The only error is for a level that does not exist.
	encoder, _ := flate.NewWriter(io.Discard, flate.BestSpeed)
	return encoder
}}

// deflateBlock is the deflateFunc that a sealer uses: compress/flate at level 1. Its
// exact output differs between releases of Go, and nothing may rely on it (ADR 0073
// §1, §8).
func deflateBlock(w io.Writer, p []byte) error {
	encoder := encoders.Get().(*flate.Writer)
	encoder.Reset(w)
	_, err := encoder.Write(p)
	if err == nil {
		err = encoder.Close()
	}
	// Not deferred, so that an encoder that panicked is not used again.
	encoder.Reset(io.Discard)
	encoders.Put(encoder)
	return err
}

// inflater is a decoder with its source. The source has ReadByte, so the decoder takes
// no byte after the end of the stream, and what is left in it follows the stream.
type inflater struct {
	source  bytes.Reader
	decoder io.ReadCloser // reads source
	buf     [4096]byte
}

// inflaters holds *inflater values at rest. None of them holds a caller's buffer.
var inflaters = sync.Pool{New: func() any {
	in := new(inflater)
	in.decoder = flate.NewReader(&in.source)
	return in
}}

// newInflater returns an inflater at the start of the stream z.
func newInflater(z []byte) *inflater {
	in := inflaters.Get().(*inflater)
	in.source.Reset(z)
	// Every decoder of compress/flate is a Resetter, and without a dictionary Reset
	// has no error.
	_ = in.decoder.(flate.Resetter).Reset(&in.source, nil)
	return in
}

// release gives in back. Its user does not defer it, so that a decoder that panicked is
// not used again.
func (in *inflater) release() {
	in.source.Reset(nil)
	inflaters.Put(in)
}

// ended reports whether the stream ends where in stands, and has no byte after its end.
// The decoder can have given every byte and not yet have seen the end, so it is asked
// for one byte more. compress/flate ignores what follows a stream.
func (in *inflater) ended() bool {
	_, err := io.ReadFull(in.decoder, in.buf[:1])
	return err == io.EOF && in.source.Len() == 0
}

// inflate fills out with what z expands to. It returns false unless z gives exactly
// len(out) bytes, ends there, and has no byte after its end (ADR 0073 §5).
func inflate(z, out []byte) bool {
	in := newInflater(z)
	_, err := io.ReadFull(in.decoder, out)
	ok := err == nil && in.ended()
	in.release()
	return ok
}

// inflatesTo reports whether inflate would fill a buffer with exactly p. It needs no
// buffer of that size (ADR 0073 §9).
func inflatesTo(z, p []byte) bool {
	in := newInflater(z)
	ok := in.gives(p) && in.ended()
	in.release()
	return ok
}

// gives reports whether the next len(p) bytes of the stream are p.
func (in *inflater) gives(p []byte) bool {
	for len(p) > 0 {
		part := in.buf[:min(len(p), len(in.buf))]
		if _, err := io.ReadFull(in.decoder, part); err != nil || !bytes.Equal(part, p[:len(part)]) {
			return false
		}
		p = p[len(part):]
	}
	return true
}

// compressedLimit is the largest compressed body for a plaintext of n bytes: n -
// ceil(n/8). A block that saves less is stored without compression (ADR 0073 §8).
func compressedLimit(n int) int {
	return n - n/8 - min(n%8, 1)
}

// compresses reports whether Seal tries a compressed body for kind k (ADR 0073 §8).
func compresses(k Kind, encrypted bool) bool {
	switch k {
	case KindData:
		return true
	case KindInodeFile:
		// One block holds small files of several owners, so in an encrypted filesystem
		// its length could help one of them to guess the content of another's.
		return !encrypted
	}
	return false
}

// compressor is what a sealer of a filesystem with CompressionDeflate has. It is safe
// for concurrent use, if deflate is not changed meanwhile.
type compressor struct {
	deflate deflateFunc

	mu     sync.Mutex
	faults int64
	first  CompressFault // zero while faults is 0
}

// newCompressor returns a compressor that uses deflateBlock.
func newCompressor() *compressor {
	return &compressor{deflate: deflateBlock}
}

// compress writes the stream for p into dst[:0], and never past the capacity of dst.
// It returns false if the stream does not fit, or after a fault, which it counts under
// k and name. The result shares the memory of dst.
//
// It expands the stream again before it returns true: a fault in the compressor would
// otherwise be found only by a later fetch, when p may exist nowhere else. A panic in
// the compressor is the caller's to see (ADR 0073 §9).
func (c *compressor) compress(k Kind, name Name, p, dst []byte) (z []byte, ok bool) {
	w := boundedWriter{b: dst[:0]}
	err := c.deflate(&w, p)
	if w.full {
		// This comes first: whatever the compressor returned after it is no fault.
		return nil, false
	}
	if err != nil || !inflatesTo(w.b, p) {
		c.countFault(k, name)
		return nil, false
	}
	return w.b, true
}

func (c *compressor) countFault(k Kind, name Name) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.faults == 0 {
		c.first = CompressFault{Kind: k, Name: name}
	}
	c.faults++
}

// counts returns the number of faults and the first of them. It works on a nil
// compressor, which a filesystem that does not compress has (ADR 0073 §14).
func (c *compressor) counts() (n int64, first CompressFault) {
	if c == nil {
		return 0, CompressFault{}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.faults, c.first
}

// errFull stops a compressor whose stream does not fit. Nobody outside sees it.
var errFull = errors.New("seal: the compressed block does not fit")

// boundedWriter appends to b, and never past its capacity. Once a write did not fit it
// is full for good, since a later and shorter one would leave a gap in the stream.
type boundedWriter struct {
	b    []byte
	full bool
}

func (w *boundedWriter) Write(p []byte) (int, error) {
	if w.full || len(p) > cap(w.b)-len(w.b) {
		w.full = true
		return 0, errFull
	}
	w.b = append(w.b, p...)
	return len(p), nil
}
