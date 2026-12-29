// Clean-room tests of the coders and of the compressor, written from ADR 0073 §8, §9, §14
// and §16 without sight of the implementation. They are in package seal because none of
// these names is exported.
//
// No test here compares the output of the compressor with fixed bytes: it differs between
// versions of Go (ADR 0073 §1). A fixed stream is only ever expanded.
package seal

import (
	"bytes"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"runtime"
	"sync"
	"testing"
)

// deflateTestStrata is what the fixed streams give, but for deflateTestEmpty.
var deflateTestStrata = []byte("strata")

const (
	deflateTestEmpty = "010000ffff"
	deflateTestZ1    = "010600f9ff737472617461"
	deflateTestZ2    = "000300fcff737472010300fcff617461"
)

func deflateTestHex(t *testing.T, s string) []byte {
	t.Helper()
	b, err := hex.DecodeString(s)
	if err != nil {
		t.Fatalf("a stream of this test is not hex: %v", err)
	}
	return b
}

// deflateTestShrinks is data that shrinks.
func deflateTestShrinks(n int) []byte {
	b := make([]byte, n)
	for i := range b {
		b[i] = "strata stores itself in a bucket. "[i%34]
	}
	return b
}

// deflateTestRandom is data that does not shrink. It is the same in each run.
func deflateTestRandom(n int) []byte {
	b := make([]byte, n)
	r := rand.New(rand.NewPCG(73, uint64(n)))
	for i := range b {
		b[i] = byte(r.Uint32())
	}
	return b
}

// deflateTestStored is a stream of one stored block that gives p.
func deflateTestStored(p string) []byte {
	n := len(p)
	return append([]byte{1, byte(n), byte(n >> 8), ^byte(n), ^byte(n >> 8)}, p...)
}

// deflateTestStream is what deflateBlock writes for p.
func deflateTestStream(t *testing.T, p []byte) []byte {
	t.Helper()
	var z bytes.Buffer
	if err := deflateBlock(&z, p); err != nil {
		t.Fatalf("deflateBlock of %d bytes = %v, want nil (ADR 0073 §14)", len(p), err)
	}
	return z.Bytes()
}

// deflateTestGives checks that z gives exactly p, and that inflate writes nothing behind out.
func deflateTestGives(t *testing.T, what string, z, p []byte) {
	t.Helper()
	const guard = 8
	buffer := bytes.Repeat([]byte{0xa5}, len(p)+guard)
	if !inflate(z, buffer[:len(p)]) {
		t.Errorf("%s: inflate = false, want true (ADR 0073 §14)", what)
	} else if !bytes.Equal(buffer[:len(p)], p) {
		t.Errorf("%s: inflate gives other bytes, want the %d of the plaintext (ADR 0073 §14)", what, len(p))
	}
	if !bytes.Equal(buffer[len(p):], bytes.Repeat([]byte{0xa5}, guard)) {
		t.Errorf("%s: inflate writes behind the end of out (ADR 0073 §14)", what)
	}
	if !inflatesTo(z, p) {
		t.Errorf("%s: inflatesTo = false, want true (ADR 0073 §14)", what)
	}
}

// deflateTestRefused checks that z does not give p.
func deflateTestRefused(t *testing.T, what string, z, p []byte) {
	t.Helper()
	if inflate(z, make([]byte, len(p))) {
		t.Errorf("%s: inflate = true, want false (ADR 0073 §14)", what)
	}
	if inflatesTo(z, p) {
		t.Errorf("%s: inflatesTo = true, want false (ADR 0073 §14)", what)
	}
}

func TestCompressedLimit(t *testing.T) {
	for _, c := range []struct{ n, want int }{
		{0, 0}, {1, 0}, {8, 7}, {9, 7}, {65536, 57344}, {1048576, 917504},
	} {
		if got := compressedLimit(c.n); got != c.want {
			t.Errorf("compressedLimit(%d) = %d, want %d (ADR 0073 §8)", c.n, got, c.want)
		}
	}
}

func TestCompresses(t *testing.T) {
	for _, c := range []struct {
		kind             Kind
		plain, encrypted bool
	}{
		{KindData, true, true},
		{KindInodeFile, true, false},
		{KindDirent, false, false},
		{KindIndirect, false, false},
	} {
		if got := compresses(c.kind, false); got != c.plain {
			t.Errorf("compresses(%v) in a plain filesystem = %v, want %v (ADR 0073 §8)", c.kind, got, c.plain)
		}
		if got := compresses(c.kind, true); got != c.encrypted {
			t.Errorf("compresses(%v) in an encrypted filesystem = %v, want %v (ADR 0073 §8)", c.kind, got, c.encrypted)
		}
	}
}

func TestDeflateRoundTrip(t *testing.T) {
	for _, n := range []int{0, 1, 15, 16, 17, 65536, 1048576} {
		for _, c := range []struct {
			name string
			p    []byte
		}{
			{"data that shrinks", deflateTestShrinks(n)},
			{"random data", deflateTestRandom(n)},
		} {
			before := bytes.Clone(c.p)
			z := deflateTestStream(t, c.p)
			if !bytes.Equal(c.p, before) {
				t.Errorf("deflateBlock changed its %d bytes of %s, want them left alone (ADR 0073 §14)", n, c.name)
			}
			deflateTestGives(t, fmt.Sprintf("%d bytes of %s", n, c.name), z, c.p)
		}
	}
	if n := len(deflateTestStream(t, deflateTestShrinks(65536))); n > compressedLimit(65536) {
		t.Errorf("65536 bytes of repeated text give a stream of %d bytes, want at most %d, or no test here compresses (ADR 0073 §8)", n, compressedLimit(65536))
	}
}

func TestInflateFixedStreams(t *testing.T) {
	deflateTestGives(t, deflateTestEmpty, deflateTestHex(t, deflateTestEmpty), nil)
	deflateTestGives(t, deflateTestZ1, deflateTestHex(t, deflateTestZ1), deflateTestStrata)
	deflateTestGives(t, deflateTestZ2, deflateTestHex(t, deflateTestZ2), deflateTestStrata)
	if !bytes.Equal(deflateTestStored("strata"), deflateTestHex(t, deflateTestZ1)) {
		t.Error("the helper deflateTestStored does not build the first fixed stream")
	}
}

func TestInflateRefuses(t *testing.T) {
	text := deflateTestShrinks(300)
	for _, c := range []struct {
		name string
		z, p []byte
	}{
		{"the empty stream", deflateTestHex(t, deflateTestEmpty), nil},
		{"one stored block", deflateTestHex(t, deflateTestZ1), deflateTestStrata},
		{"two stored blocks", deflateTestHex(t, deflateTestZ2), deflateTestStrata},
		{"a stream of deflateBlock", deflateTestStream(t, text), text},
		{"a stream of deflateBlock for random data", deflateTestStream(t, deflateTestRandom(300)), deflateTestRandom(300)},
	} {
		deflateTestGives(t, c.name, c.z, c.p)

		if len(c.p) > 0 {
			deflateTestRefused(t, c.name+", an output one byte shorter", c.z, c.p[:len(c.p)-1])
			deflateTestRefused(t, c.name+", no output", c.z, nil)
		}
		deflateTestRefused(t, c.name+", an output one byte longer", c.z, append(bytes.Clone(c.p), 0))
		for n := range len(c.z) {
			deflateTestRefused(t, fmt.Sprintf("%s, cut to %d of %d bytes", c.name, n, len(c.z)), c.z[:n:n], c.p)
		}
		for _, tail := range [][]byte{{0}, {1}, {0xff}, deflateTestHex(t, deflateTestEmpty)} {
			deflateTestRefused(t, fmt.Sprintf("%s, and %x after it", c.name, tail), append(bytes.Clone(c.z), tail...), c.p)
		}
		for i := range c.p {
			other := bytes.Clone(c.p)
			other[i] ^= 1
			if inflatesTo(c.z, other) {
				t.Errorf("%s: inflatesTo = true for a plaintext with another byte %d, want false (ADR 0073 §14)", c.name, i)
			}
		}
	}
	deflateTestRefused(t, "a block of the type that RFC 1951 reserves", []byte{0x07, 0, 0, 0}, deflateTestStrata)
}

// ADR 0073 §9: the check before an upload compares the whole block, through a small buffer.
// The lengths are at, behind and far behind 4 KiB, so that one that stops early shows.
func TestInflateRefusesFarIntoABlock(t *testing.T) {
	for _, n := range []int{4096, 4097, 8192, 65536} {
		p := deflateTestShrinks(n)
		z := deflateTestStream(t, p)
		what := fmt.Sprintf("%d bytes that shrink", n)
		deflateTestGives(t, what, z, p)

		for _, i := range []int{0, 4095, 4096, n / 2, n - 1} {
			if i >= n {
				continue
			}
			other := bytes.Clone(p)
			other[i] ^= 1
			if inflatesTo(z, other) {
				t.Errorf("%s: inflatesTo = true for a plaintext with another byte %d, want false (ADR 0073 §9)", what, i)
			}
		}
		deflateTestRefused(t, what+", an output one byte shorter", z, p[:n-1])
		deflateTestRefused(t, what+", an output one byte longer", z, append(bytes.Clone(p), 0))
		deflateTestRefused(t, what+", the stream without its last byte", z[:len(z)-1:len(z)-1], p)
		deflateTestRefused(t, what+", a byte after the stream", append(bytes.Clone(z), 0), p)
	}
}

// deflateTestAllocated is the least that f allocates in a few runs, so that something that
// runs beside it once does not count.
func deflateTestAllocated(f func()) uint64 {
	least := ^uint64(0)
	for range 5 {
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		f()
		runtime.ReadMemStats(&after)
		least = min(least, after.TotalAlloc-before.TotalAlloc)
	}
	return least
}

// Property 12 of ADR 0073 §16, at the decoder. This test covers memory alone. A decoder that
// expands the whole stream and throws it away passes here too: only review shows that the
// decoder stops at the first byte beyond the output.
func TestInflateOfABomb(t *testing.T) {
	const size, limit = 16 << 20, 1 << 20
	zeros := make([]byte, size)
	z := deflateTestStream(t, zeros)
	if len(z) >= limit {
		t.Fatalf("16 MiB of zeros give a stream of %d bytes, want less than 1 MiB, or this test shows nothing", len(z))
	}
	small := make([]byte, 1000)
	for _, c := range []struct {
		name string
		call func() bool
		want bool
	}{
		{"inflate into 1000 bytes", func() bool { return inflate(z, small) }, false},
		{"inflatesTo with 1000 bytes", func() bool { return inflatesTo(z, small) }, false},
		{"inflatesTo with all 16 MiB", func() bool { return inflatesTo(z, zeros) }, true},
	} {
		got := !c.want
		allocated := deflateTestAllocated(func() { got = c.call() })
		if got != c.want {
			t.Errorf("a stream of 16 MiB: %s = %v, want %v (ADR 0073 §14)", c.name, got, c.want)
		}
		if allocated >= limit {
			t.Errorf("a stream of 16 MiB: %s allocates %d bytes, want less than %d (ADR 0073 §16, property 12)", c.name, allocated, limit)
		}
	}
}

// deflateTestWrites is a deflateFunc that writes these parts, also after a write that
// failed. end gets the first error of a write, and gives what the deflateFunc returns.
func deflateTestWrites(end func(err error) error, parts ...[]byte) deflateFunc {
	return func(w io.Writer, _ []byte) error {
		var first error
		for _, part := range parts {
			if _, err := w.Write(part); err != nil && first == nil {
				first = err
			}
		}
		return end(first)
	}
}

func deflateTestPass(err error) error { return err }

var errDeflateTest = errors.New("this compressor failed")

func deflateTestBytes(z []byte) [][]byte {
	var parts [][]byte
	for i := range z {
		parts = append(parts, z[i:i+1])
	}
	return parts
}

// deflateTestCounts checks counts.
func deflateTestCounts(t *testing.T, what string, c *compressor, n int64, first CompressFault) {
	t.Helper()
	if gotN, gotFirst := c.counts(); gotN != n || gotFirst != first {
		t.Errorf("%s: counts = %d, %+v, want %d, %+v (ADR 0073 §9, §14)", what, gotN, gotFirst, n, first)
	}
}

// Property 8 of ADR 0073 §16, at the compressor: the stream may fill dst, and no more. A
// stream that does not fit is no fault (§9).
func TestCompressStopsAtTheCapacity(t *testing.T) {
	z := deflateTestHex(t, deflateTestZ1)
	const start, untouched = 16, 0xa5
	for _, parts := range []struct {
		name  string
		parts [][]byte
	}{
		{"in one write", [][]byte{z}},
		{"byte by byte", deflateTestBytes(z)},
		{"with its last byte alone", [][]byte{z[:len(z)-1], z[len(z)-1:]}},
	} {
		for _, room := range []int{len(z), len(z) - 1, 1, 0} {
			for _, end := range []struct {
				name string
				end  func(err error) error
			}{
				{"passes the error of the write on", deflateTestPass},
				{"returns nil", func(error) error { return nil }},
				{"returns another error", func(error) error { return errDeflateTest }},
			} {
				fits := room == len(z)
				if fits && end.name == "returns another error" {
					continue // that is a fault
				}
				what := fmt.Sprintf("a stream of %d bytes %s, room for %d, and the compressor %s", len(z), parts.name, room, end.name)
				buffer := bytes.Repeat([]byte{untouched}, 64)
				dst := buffer[start : start+min(2, room) : start+room]
				c := newCompressor()
				c.deflate = deflateTestWrites(end.end, parts.parts...)
				got, ok := c.compress(KindData, Name{1}, deflateTestStrata, dst)
				if ok != fits {
					t.Errorf("%s: ok = %v, want %v (ADR 0073 §8)", what, ok, fits)
				}
				if fits && ok {
					if !bytes.Equal(got, z) {
						t.Errorf("%s: the result is %x, want %x (ADR 0073 §14)", what, got, z)
					} else if &got[0] != &buffer[start] {
						t.Errorf("%s: the result is not at the start of dst, want its memory (ADR 0073 §14)", what)
					}
				}
				for i, b := range buffer {
					if (i < start || i >= start+room) && b != untouched {
						t.Errorf("%s: byte %d of the array was written, want only %d to %d (ADR 0073 §14)", what, i, start, start+room)
					}
				}
				deflateTestCounts(t, what, c, 0, CompressFault{})
			}
		}
	}

	// A write that does not fit, and then a sound stream that would.
	c := newCompressor()
	c.deflate = deflateTestWrites(func(error) error { return nil }, make([]byte, len(z)+1), z)
	if _, ok := c.compress(KindData, Name{1}, deflateTestStrata, make([]byte, 0, len(z))); ok {
		t.Error("a write that does not fit, and then a stream that does: ok = true, want false (ADR 0073 §8)")
	}
	deflateTestCounts(t, "a write that does not fit, and then a stream that does", c, 0, CompressFault{})
}

// The compressor as newCompressor makes it, in a buffer of the size that §8 gives.
func TestCompressWithDeflateBlock(t *testing.T) {
	for _, n := range []int{4096, 65536, 1048576} {
		c := newCompressor()
		p := deflateTestShrinks(n)
		z, ok := c.compress(KindData, Name{1}, p, make([]byte, 0, compressedLimit(n)))
		if !ok || len(z) > compressedLimit(n) {
			t.Errorf("compress of %d bytes that shrink gives %d bytes, %v, want at most %d and true (ADR 0073 §8)", n, len(z), ok, compressedLimit(n))
		} else {
			deflateTestGives(t, fmt.Sprintf("compress of %d bytes", n), z, p)
		}
		if _, ok := c.compress(KindData, Name{2}, deflateTestRandom(n), make([]byte, 0, compressedLimit(n))); ok {
			t.Errorf("compress of %d random bytes: ok = true, want false (ADR 0073 §8)", n)
		}
		deflateTestCounts(t, fmt.Sprintf("%d bytes that shrink and %d random ones", n, n), c, 0, CompressFault{})
	}
}

// Properties 19 and 20 of ADR 0073 §16, at the compressor. One compressor meets all the
// faults, so the test also shows that the first one stays.
func TestCompressFaults(t *testing.T) {
	z := deflateTestHex(t, deflateTestZ1)
	type fault struct {
		name    string
		deflate deflateFunc
	}
	fails := func(error) error { return errDeflateTest }
	faults := []fault{
		{"another plaintext", deflateTestWrites(deflateTestPass, deflateTestStored("Strata"))},
		{"a plaintext one byte shorter", deflateTestWrites(deflateTestPass, deflateTestStored("strat"))},
		{"a plaintext one byte longer", deflateTestWrites(deflateTestPass, deflateTestStored("strata!"))},
		{"an error and no byte", deflateTestWrites(fails)},
		{"an error after half of the stream", deflateTestWrites(fails, z[:6])},
		{"an error after a sound stream", deflateTestWrites(fails, z)},
		{"a byte after the stream", deflateTestWrites(deflateTestPass, z, []byte{0})},
		{"the stream twice", deflateTestWrites(deflateTestPass, z, z)},
		{"bytes that are no stream", deflateTestWrites(deflateTestPass, []byte{0x07, 0, 0, 0})},
	}
	for n := range len(z) {
		faults = append(faults, fault{fmt.Sprintf("a stream cut to %d bytes", n), deflateTestWrites(deflateTestPass, z[:n])})
	}

	kinds := []Kind{KindInodeFile, KindData, KindIndirect, KindDirent}
	first := CompressFault{Kind: KindInodeFile, Name: Name{0: 1, 31: 7}}
	c := newCompressor()
	deflateTestCounts(t, "a new compressor", c, 0, CompressFault{})
	for i, f := range faults {
		c.deflate = f.deflate
		if _, ok := c.compress(kinds[i%len(kinds)], Name{0: byte(i + 1), 31: 7}, deflateTestStrata, make([]byte, 0, 64)); ok {
			t.Errorf("a compressor that gives %s: ok = true, want false (ADR 0073 §9)", f.name)
		}
		deflateTestCounts(t, "after "+f.name, c, int64(i+1), first)

		c.deflate = deflateTestWrites(deflateTestPass, z)
		if got, ok := c.compress(KindData, Name{99}, deflateTestStrata, make([]byte, 0, 64)); !ok || !bytes.Equal(got, z) {
			t.Errorf("a sound stream after %s: compress = %x, %v, want %x and true (ADR 0073 §9)", f.name, got, ok, z)
		}
		deflateTestCounts(t, "a sound stream after "+f.name, c, int64(i+1), first)
	}
}

// ADR 0073 §9: a fault in the last byte of a large block is found too.
func TestCompressFindsAFaultAtTheEndOfABlock(t *testing.T) {
	p := deflateTestShrinks(65536)
	other := bytes.Clone(p)
	other[len(other)-1] ^= 1
	z := deflateTestStream(t, other)

	c := newCompressor()
	c.deflate = deflateTestWrites(deflateTestPass, z)
	fault := CompressFault{Kind: KindData, Name: Name{1}}
	if _, ok := c.compress(fault.Kind, fault.Name, p, make([]byte, 0, len(z))); ok {
		t.Error("a stream that gives another last byte of 65536: ok = true, want false (ADR 0073 §9)")
	}
	deflateTestCounts(t, "a stream that gives another last byte of 65536", c, 1, fault)
}

// ADR 0073 §9: "A panic in the compressor is not caught." It is no fault that is counted.
func TestCompressDoesNotCatchAPanic(t *testing.T) {
	c := newCompressor()
	c.deflate = func(io.Writer, []byte) error { panic(errDeflateTest) }
	func() {
		defer func() {
			if got := recover(); got != errDeflateTest {
				t.Errorf("compress with a compressor that panics: recover = %v, want %v itself (ADR 0073 §9)", got, errDeflateTest)
			}
		}()
		c.compress(KindData, Name{1}, deflateTestStrata, make([]byte, 0, 64))
		t.Error("compress returned after a panic in the compressor, want the panic (ADR 0073 §9)")
	}()
	deflateTestCounts(t, "after a panic in the compressor", c, 0, CompressFault{})
}

// Property 20 of ADR 0073 §16, for the race detector too.
func TestCompressFaultsFromManyGoroutines(t *testing.T) {
	const goroutines, rounds = 16, 50
	kinds := []Kind{KindData, KindIndirect, KindInodeFile, KindDirent}
	faultOf := func(g, round int) CompressFault {
		return CompressFault{Kind: kinds[(g+round)%len(kinds)], Name: Name{0: byte(g + 1), 1: byte(round), 31: 7}}
	}
	isOne := func(f CompressFault) bool {
		g, round := int(f.Name[0])-1, int(f.Name[1])
		return g >= 0 && g < goroutines && round < rounds && f == faultOf(g, round)
	}

	c := newCompressor()
	c.deflate = func(w io.Writer, p []byte) error {
		if len(p) == len(deflateTestStrata) {
			return errDeflateTest
		}
		return deflateBlock(w, p)
	}
	var wg sync.WaitGroup
	start := make(chan struct{})
	for g := range goroutines {
		p := deflateTestShrinks(4096 + g)
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			var seen CompressFault
			for round := range rounds {
				f := faultOf(g, round)
				if _, ok := c.compress(f.Kind, f.Name, deflateTestStrata, make([]byte, 0, 64)); ok {
					t.Error("compress with an error in a goroutine: ok = true, want false (ADR 0073 §9)")
				}
				n, first := c.counts()
				if n <= int64(round) || !isOne(first) || round > 0 && first != seen {
					t.Errorf("counts after %d faults of this goroutine = %d, %+v, want at least as many, and the first fault, which was %+v (ADR 0073 §9)", round+1, n, first, seen)
				}
				seen = first
				if z, ok := c.compress(KindData, Name{200}, p, make([]byte, 0, compressedLimit(len(p)))); !ok || !inflatesTo(z, p) {
					t.Errorf("compress of %d bytes in a goroutine gives %d bytes, %v, want a stream for them (ADR 0073 §14)", len(p), len(z), ok)
				}
			}
		}()
	}
	close(start)
	wg.Wait()
	if n, first := c.counts(); n != goroutines*rounds || !isOne(first) {
		t.Errorf("counts = %d, %+v, want %d and one of the faults (ADR 0073 §9)", n, first, goroutines*rounds)
	}
}

func TestCountsOfANilCompressor(t *testing.T) {
	deflateTestCounts(t, "a nil compressor", nil, 0, CompressFault{})
}
