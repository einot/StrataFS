// Clean-room tests of DirHash, the hash that orders the names of a directory, written
// without sight of the implementation. They are in package seal because the hash of a
// digest that begins with zeros can only be judged inside the package.
//
// Spec: ADR 0066 §1 and §12 (property 2, vectors H1 to H8), ADR 0062 §13.
package seal

import (
	"encoding/hex"
	"fmt"
	"strings"
	"sync"
	"testing"
)

// dirHashTestG2 and dirHashTestG3 are G2.object and G3.object of ADR 0062 §14.
const (
	dirHashTestG2 = "7374726174612066696c6573797374656d20636f6e66696775726174696f6e0a666f726d617420330a656e6372797074696f6e206165732d3235362d67636d0a636f6d7072657373696f6e206e6f6e650a6d61782d6368756e6b20313034383537360a696420613061316132613361346135613661376138613961616162616361646165616662306231623262336234623562366237623862396261626262636264626562660a636865636b20363532346237376134376434353835613033626330633433386539653437323533623861623065636665633966306562353239663137633835636434616531300a"
	dirHashTestG3 = "7374726174612066696c6573797374656d20636f6e66696775726174696f6e0a666f726d617420330a656e6372797074696f6e206e6f6e650a636f6d7072657373696f6e206e6f6e650a6d61782d6368756e6b20313034383537360a696420613061316132613361346135613661376138613961616162616361646165616662306231623262336234623562366237623862396261626262636264626562660a636865636b20356638313930653539623235386236663038626464626530646133376265323132636334396430303439656364316363353761633737623639643638383230330a"
)

// dirHashTestMax is the largest hash (ADR 0066 §1).
const dirHashTestMax uint64 = 1<<56 - 1

// dirHashTestMode is one of the two modes of a filesystem. Its golden object is in hex.
type dirHashTestMode struct {
	name   string
	golden string
	create func(maxChunk uint32, key *Key) ([]byte, error)
	unlock func(object []byte, key *Key) (Sealer, error)
}

var dirHashTestEncrypted = dirHashTestMode{
	name:   "encrypted",
	golden: dirHashTestG2,
	create: func(maxChunk uint32, key *Key) ([]byte, error) { return NewKeyedConfig(maxChunk, CompressionNone, key) },
	unlock: UnlockKeyed,
}

var dirHashTestPlain = dirHashTestMode{
	name:   "plain",
	golden: dirHashTestG3,
	create: func(maxChunk uint32, _ *Key) ([]byte, error) { return NewPlainConfig(maxChunk, CompressionNone) },
	unlock: func(object []byte, _ *Key) (Sealer, error) { return UnlockPlain(object) },
}

var dirHashTestModes = []dirHashTestMode{dirHashTestEncrypted, dirHashTestPlain}

// dirHashTestKey is a Key of the bytes 00 to 1f, which is K of ADR 0062 §14.
func dirHashTestKey(t *testing.T) *Key {
	t.Helper()
	b := make([]byte, 32)
	for i := range b {
		b[i] = byte(i)
	}
	key, err := NewKey(b)
	if err != nil {
		t.Fatalf("NewKey of 32 bytes: %v, want a Key (ADR 0062 §13)", err)
	}
	return key
}

func (m dirHashTestMode) sealerOf(t *testing.T, object []byte) Sealer {
	t.Helper()
	s, err := m.unlock(object, dirHashTestKey(t))
	if err != nil {
		t.Fatalf("unlocking a valid %s configuration object: %v, want a sealer (ADR 0062 §13)", m.name, err)
	}
	return s
}

// goldenSealer returns a new sealer of the golden object.
func (m dirHashTestMode) goldenSealer(t *testing.T) Sealer {
	t.Helper()
	object, err := hex.DecodeString(m.golden)
	if err != nil {
		t.Fatalf("the golden %s object of this test is not hex: %v", m.name, err)
	}
	return m.sealerOf(t, object)
}

// randomSealer returns a sealer of a new filesystem, which has a random id and the
// key of dirHashTestKey.
func (m dirHashTestMode) randomSealer(t *testing.T) Sealer {
	t.Helper()
	object, err := m.create(1<<20, dirHashTestKey(t))
	if err != nil {
		t.Fatalf("making a new %s configuration object: %v, want its bytes (ADR 0062 §13)", m.name, err)
	}
	return m.sealerOf(t, object)
}

// ADR 0066 §12, property 2: the vectors H1 to H8.
func TestDirHashVectors(t *testing.T) {
	long := strings.Repeat("x", 255)
	for _, c := range []struct {
		vector string
		mode   dirHashTestMode
		name   string
		want   string
	}{
		{"H1", dirHashTestEncrypted, "a", "527c4123590ccd"},
		{"H2", dirHashTestEncrypted, "notes.txt", "8dfaa1bae6f59d"},
		{"H3", dirHashTestEncrypted, "\xc3\xa9", "f783c71f69cf7d"},
		{"H4", dirHashTestEncrypted, long, "4a30145e45e9df"},
		{"H5", dirHashTestPlain, "a", "a4d958f875fa5f"},
		{"H6", dirHashTestPlain, "notes.txt", "4096af0e02022e"},
		{"H7", dirHashTestPlain, "\xc3\xa9", "4cfb698753a62d"},
		{"H8", dirHashTestPlain, long, "5430a75d3e2331"},
	} {
		t.Run(c.vector, func(t *testing.T) {
			if got := fmt.Sprintf("%014x", c.mode.goldenSealer(t).DirHash(c.name)); got != c.want {
				t.Errorf("%s: DirHash(%q) = %s, want %s (ADR 0066 §12, %s)", c.mode.name, c.name, got, c.want, c.vector)
			}
		})
	}
}

// ADR 0066 §1: "the first 7 bytes of digest, big-endian; if that is 0, then 1".
func TestDirHashOfADigestIsNeverZero(t *testing.T) {
	// digest gives the first six bytes, the seventh, and the 25 that do not count.
	digest := func(first, seventh, rest byte) [32]byte {
		var d [32]byte
		for i := range d {
			switch {
			case i < 6:
				d[i] = first
			case i == 6:
				d[i] = seventh
			default:
				d[i] = rest
			}
		}
		return d
	}
	for _, c := range []struct {
		digest [32]byte
		want   uint64
	}{
		{digest(0, 0, 0), 1},
		{digest(0, 0, 0xff), 1},
		{digest(0, 1, 0), 1},
		{digest(0, 1, 0xff), 1},
		{digest(0, 2, 0), 2},
		{digest(0, 2, 0xff), 2},
		{digest(0xff, 0xff, 0xff), dirHashTestMax},
	} {
		if got := dirHash(c.digest); got != c.want {
			t.Errorf("dirHash(%x) = %#x, want %#x (ADR 0066 §1)", c.digest, got, c.want)
		}
	}
}

// ADR 0062 §13: a sealer is "immutable and safe for concurrent use".
func TestDirHashFromManyGoroutines(t *testing.T) {
	const goroutines, rounds = 16, 100
	names := []string{"a", "notes.txt", "", strings.Repeat("x", 255)}
	for _, m := range dirHashTestModes {
		t.Run(m.name, func(t *testing.T) {
			other := m.goldenSealer(t)
			want := make([]uint64, len(names))
			for i, name := range names {
				want[i] = other.DirHash(name)
			}

			shared := m.goldenSealer(t) // nothing calls its DirHash before start is closed
			start := make(chan struct{})
			var ready, done sync.WaitGroup
			ready.Add(goroutines)
			done.Add(goroutines)
			for range goroutines {
				go func() {
					defer done.Done()
					ready.Done()
					<-start
					for range rounds {
						for i, name := range names {
							if got := shared.DirHash(name); got != want[i] {
								t.Errorf("DirHash(%q) beside other calls = %#x, want %#x as from a second sealer of the same object (ADR 0062 §13, ADR 0066 §1)", name, got, want[i])
								return
							}
						}
					}
				}()
			}
			ready.Wait()
			close(start)
			done.Wait()
		})
	}
}

// ADR 0066 §1: orderKey comes from id in both modes. Two hashes that should differ
// are equal by chance once in 2^56.
func TestDirHashDependsOnTheID(t *testing.T) {
	for _, m := range dirHashTestModes {
		t.Run(m.name, func(t *testing.T) {
			one, two := m.randomSealer(t), m.randomSealer(t)
			if one.Config().ID == two.Config().ID {
				t.Fatal("two new configuration objects have one id, want a random id in each (ADR 0062 §2)")
			}
			for _, name := range []string{"", "a", "notes.txt"} {
				if a, b := one.DirHash(name), two.DirHash(name); a == b {
					t.Errorf("DirHash(%q) = %#x under two ids, want two hashes (ADR 0066 §1)", name, a)
				}
			}
		})
	}
}

// ADR 0062 §13: DirHash "accepts every string", and gives 1 to 2^56-1. ADR 0066 §1: a
// name "is its bytes", so names that differ in one byte have different hashes, but for
// a chance of about 2^-50.
func TestDirHashAcceptsEveryString(t *testing.T) {
	names := []string{
		"",
		"\x00",
		"a",
		"a\x00",
		"\xff",
		"\xfe",
		"\ufffd",
		"\xc3",
		"\xed\xa0\x80",
		"a\xffb",
		strings.Repeat("\xff", 255),
	}
	for _, m := range dirHashTestModes {
		t.Run(m.name, func(t *testing.T) {
			s := m.goldenSealer(t)
			seen := map[uint64]string{}
			for _, name := range names {
				got := s.DirHash(name)
				if got < 1 || got > dirHashTestMax {
					t.Errorf("DirHash(%q) = %#x, want 1 to %#x (ADR 0066 §1)", name, got, dirHashTestMax)
				}
				if before, ok := seen[got]; ok {
					t.Errorf("DirHash(%q) and DirHash(%q) are both %#x, want a hash of the exact bytes (ADR 0066 §1)", before, name, got)
				}
				seen[got] = name
			}
		})
	}
}
