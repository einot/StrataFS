// The vectors V1 and V3 to V5 of ADR 0067 §13 (test 15), and the filesystem id of
// ADR 0067 §7, written without sight of the implementation.
//
// As in golden_test.go, this test's own code derives each value first, and strata is
// then compared with it.
package seal_test

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"slices"
	"strings"
	"testing"

	"strata/internal/seal"
)

const (
	v1SHA256 = "ae1b800838467cfa83701b65ef3d8310b1733eac98217c507544f2678a37814f"
	v3SHA256 = "1497369b1b6f70d8803e92d7bcb7e079a98cd843d8e0550a148c99cd3a240d2c"
	v3Tag    = "8782efb32e65d30eb6b4c8c1c7c434fd"
	v4SHA256 = "08b200f1c7d73705f11bcb92b88f686ef70f05ff3dad6a31e484ed9529f24bce"
	v4Digest = "751daaa9ad3f2f0007c4242fdb4fb159a2d889ddecb357144d2dbe010bf65dae"

	v5FilesystemID uint64 = 0x2456824fadd2b110
)

// vec67Row is one row of a table of bytes.
type vec67Row struct {
	offset int
	hex    string
}

// vec67Bytes returns n bytes with these rows, and zeros elsewhere.
func vec67Bytes(t *testing.T, n int, rows []vec67Row) []byte {
	t.Helper()
	b := make([]byte, n)
	for _, row := range rows {
		copy(b[row.offset:], unhex(t, strings.ReplaceAll(row.hex, " ", "")))
	}
	return b
}

// vec67V1 is the payload V1, typed from the tables of ADR 0067 §13 and, for F1, of
// ADR 0065 §15. A wrong digest stops the test, since every other value rests on it.
func vec67V1(t *testing.T) []byte {
	t.Helper()
	f1 := vec67Bytes(t, 256, []vec67Row{
		{8, "01 00"},
		{20, "00 00 00 00 00 03 00 00"},
		{28, "00 00 00 00 00 02 00 00"},
		{60, "00 00 00 01"},
		{64, "40 41 42 43 44 45 46 47 48 49 4a 4b 4c 4d 4e 4f"},
		{80, "50 51 52 53 54 55 56 57 58 59 5a 5b 5c 5d 5e 5f"},
		{148, "00 00 00 00 00 00 01 2c"},
		{156, "00 00 00 00 00 30 00 0a"},
	})
	payload := vec67Bytes(t, 916, []vec67Row{
		{0, "00 00 00 01"},
		{4, "00 00 00 00 00 00 00 05"},
		{12, "01 02 03 04 05 06 07 08"},
		{20, "00 00 00 00 00 00 00 09"},
		{28, "00 01 51 80"},
		{32, "10 01 06 00"},
		{36, "d0 d1 d2 d3 d4 d5 d6 d7 d8 d9 da db dc dd de df"},
		{52, "e0 e1 e2 e3 e4 e5 e6 e7 e8 e9 ea eb ec ed ee ef"},
		{68, "68 6f 73 74 2f 31"},
		{644, "00 00 00 00 00 00 00 04"},
		{652, "00 00 00 00 00 00 00 03"},
	})
	copy(payload[132:], f1)
	copy(payload[660:], f1)
	vec67CheckHex(t, "SHA-256 of V1", vec67Sum(payload), v1SHA256)
	if t.Failed() {
		t.Fatal("this test does not build V1, so no other vector can be compared")
	}
	return payload
}

func vec67Sum(b []byte) []byte {
	sum := sha256.Sum256(b)
	return sum[:]
}

func vec67CheckHex(t *testing.T, what string, got []byte, want string) {
	t.Helper()
	if !bytes.Equal(got, unhex(t, want)) {
		t.Errorf("%s = %x, want %s (ADR 0067 §13)", what, got, want)
	}
}

// vec67CheckObject compares an object with the length, the digest and the last bytes
// of a vector.
func vec67CheckObject(t *testing.T, what string, object []byte, length int, sum, last string) {
	t.Helper()
	if len(object) != length {
		t.Errorf("%s has %d bytes, want %d (ADR 0067 §13)", what, len(object), length)
		return
	}
	vec67CheckHex(t, "SHA-256 of "+what, vec67Sum(object), sum)
	vec67CheckHex(t, "the end of "+what, object[length-len(last)/2:], last)
}

// V3. SealFsinfo draws its own r and has no hook for a test (ADR 0062 §14), so the
// vector is compared with OpenFsinfo, as G7 is. For the other direction, the test
// seals again with the r that strata drew, and compares the whole object.
func TestFsinfoVectorV3(t *testing.T) {
	payload := vec67V1(t)
	s := g2Sealer(t)
	header := keyedHeader(unhex(t, g2Object), goldenID())
	object := goldenKeys().sealFsinfo(header, span(0xc0, 32), payload)
	vec67CheckObject(t, "V3", object, 1036, v3SHA256, v3Tag)
	checkFsinfoOpens(t, "V3", s, object, payload)

	sealed := mustSealFsinfo(t, s, payload)
	if len(sealed) != 1036 {
		t.Fatalf("SealFsinfo(V1) in an encrypted filesystem has %d bytes, want 1036 (ADR 0067 §13)", len(sealed))
	}
	if again := goldenKeys().sealFsinfo(header, sealed[72:104], payload); !bytes.Equal(sealed, again) {
		t.Errorf("SealFsinfo(V1) = %x, want for its r %x (ADR 0062 §5)", sealed, again)
	}
}

// V4. A plain object has no random part, so it is compared in both directions.
func TestFsinfoVectorV4(t *testing.T) {
	payload := vec67V1(t)
	s := g3Sealer(t)
	id := goldenID()
	header := slices.Concat([]byte("SFSI\x00\x03\x01\x00"), id[:], vec67Sum(unhex(t, g3Object)))
	object := slices.Concat(header, payload, vec67Sum(slices.Concat(header, payload)))
	vec67CheckObject(t, "V4", object, 1020, v4SHA256, v4Digest)
	checkFsinfoOpens(t, "V4", s, object, payload)
	vec67CheckObject(t, "SealFsinfo(V1) in a plain filesystem", mustSealFsinfo(t, s, payload), 1020, v4SHA256, v4Digest)
}

// V5, and the rule of ADR 0067 §7 for a second id. The mode, the compression and the
// max-chunk are not in the hash, so they do not change the number.
//
// No test reaches the rule that 0 becomes 1: it takes an id for which SHA-256 gives 8
// zero bytes first, and to find one takes about 2^64 tries. Only review shows it.
func TestFilesystemID(t *testing.T) {
	derive := func(id [32]byte) uint64 {
		return binary.BigEndian.Uint64(vec67Sum(append([]byte("strata/3/fsid"), id[:]...)))
	}
	if got := derive(goldenID()); got != v5FilesystemID {
		t.Fatalf("this test derives %#016x for seq(0xa0, 32), want V5 %#016x (ADR 0067 §13)", got, v5FilesystemID)
	}
	other := seqID(0x40)
	if derive(other) == v5FilesystemID {
		t.Fatal("setup: two ids derive one number, so this test shows nothing")
	}
	for _, c := range []struct {
		name   string
		config seal.Config
		want   uint64
	}{
		{"V5, from G2's object", g2Sealer(t).Config(), v5FilesystemID},
		{"V5, from G3's object", g3Sealer(t).Config(), v5FilesystemID},
		{"V5, with another max-chunk", seal.Config{Compression: seal.CompressionNone, MaxChunk: 4096, ID: goldenID()}, v5FilesystemID},
		{"V5, with deflate", seal.Config{Compression: seal.CompressionDeflate, MaxChunk: 1048576, ID: goldenID()}, v5FilesystemID},
		{"another id, plain", seal.Config{Compression: seal.CompressionNone, MaxChunk: 1048576, ID: other}, derive(other)},
		{"another id, encrypted", seal.Config{Encrypted: true, Compression: seal.CompressionNone, MaxChunk: 1048576, ID: other}, derive(other)},
	} {
		if got := c.config.FilesystemID(); got != c.want {
			t.Errorf("%s: FilesystemID() = %#016x, want %#016x (ADR 0067 §7)", c.name, got, c.want)
		}
	}
}
