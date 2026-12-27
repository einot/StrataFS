package fsinfo_test

// Test 5 of ADR 0067 §13: the vectors V1, V2 and V7. Their bytes and digests are typed
// from the ADR, and F1 from ADR 0065 §15.

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"testing"

	"strata/internal/fsinfo"
	"strata/internal/inode"
	"strata/internal/seal"
)

const (
	v1SHA256 = "ae1b800838467cfa83701b65ef3d8310b1733eac98217c507544f2678a37814f"
	v2SHA256 = "6b08ac2735af65fb9fb0c93f749bd4545825aa09243a1825b43681aac2d25414"
	v7SHA256 = "61a775915418652bca08150559edb002946f9e82e73597fb449f3af17d8584d1"
)

// piece is one row of a vector: the bytes at an offset.
type piece struct {
	off int
	hex string
}

func write(p []byte, pieces ...piece) {
	for _, row := range pieces {
		b, err := hex.DecodeString(strings.ReplaceAll(row.hex, " ", ""))
		if err != nil {
			panic(err)
		}
		copy(p[row.off:], b)
	}
}

// f1Raw is the vector F1 of ADR 0065 §15, an inode file's own record.
func f1Raw() inode.Raw {
	var r inode.Raw
	write(r[:],
		piece{8, "01 00"},
		piece{20, "00 00 00 00 00 03 00 00"},
		piece{28, "00 00 00 00 00 02 00 00"},
		piece{60, "00 00 00 01"},
		piece{64, "40 41 42 43 44 45 46 47 48 49 4a 4b 4c 4d 4e 4f"},
		piece{80, "50 51 52 53 54 55 56 57 58 59 5a 5b 5c 5d 5e 5f"},
		piece{148, "00 00 00 00 00 00 01 2c"},
		piece{156, "00 00 00 00 00 30 00 0a"},
	)
	return r
}

// f1Record is what F1 says.
func f1Record() inode.FileRecord {
	var r inode.FileRecord
	r.Tree.Size = 196_608
	r.Tree.Used = 131_072
	r.Tree.Depth = 1
	r.Tree.Name = seal.Name{
		0x40, 0x41, 0x42, 0x43, 0x44, 0x45, 0x46, 0x47, 0x48, 0x49, 0x4a, 0x4b, 0x4c, 0x4d, 0x4e, 0x4f,
		0x50, 0x51, 0x52, 0x53, 0x54, 0x55, 0x56, 0x57, 0x58, 0x59, 0x5a, 0x5b, 0x5c, 0x5d, 0x5e, 0x5f,
	}
	r.Inodes = 300
	r.Bytes = 3_145_738
	return r
}

// vectorV1 is the payload V1 of ADR 0067 §13.
func vectorV1() []byte {
	p := make([]byte, 916)
	write(p,
		piece{0, "00 00 00 01"},
		piece{4, "00 00 00 00 00 00 00 05"},
		piece{12, "01 02 03 04 05 06 07 08"},
		piece{20, "00 00 00 00 00 00 00 09"},
		piece{28, "00 01 51 80"},
		piece{32, "10 01 06 00"},
		piece{36, "d0 d1 d2 d3 d4 d5 d6 d7 d8 d9 da db dc dd de df"},
		piece{52, "e0 e1 e2 e3 e4 e5 e6 e7 e8 e9 ea eb ec ed ee ef"},
		piece{68, "68 6f 73 74 2f 31"},
		piece{644, "00 00 00 00 00 00 00 04"},
		piece{652, "00 00 00 00 00 00 00 03"},
	)
	f1 := f1Raw()
	copy(p[132:], f1[:])
	copy(p[660:], f1[:])
	return p
}

// v1Info is what V1 says.
func v1Info() *fsinfo.Info {
	i := new(fsinfo.Info)
	i.Level = 1
	i.Epoch = 5
	i.Time = 0x0102030405060708
	i.Change = 9
	i.Window = 86_400
	i.Keep = 16
	i.Writer = id(0xd0)
	i.Attempt = id(0xe0)
	i.Label = "host/1"
	i.Active = f1Record()
	i.Retained = []fsinfo.Root{{Epoch: 4, Time: 3, File: f1Record()}}
	return i
}

// vectorV2 is the payload V2 of ADR 0067 §13: V1 with four changes.
func vectorV2() []byte {
	p := append(vectorV1(), make([]byte, 6)...)
	write(p,
		piece{0, "00 00 00 02"},
		piece{35, "01"},
		piece{720, "10"},
		piece{916, "aa bb cc dd ee ff"},
	)
	return p
}

// vectorV7 is the payload V7 of ADR 0067 §13: V1 with a reservation.
func vectorV7() []byte {
	p := append(vectorV1(), make([]byte, 24)...)
	write(p,
		piece{35, "01"},
		piece{916, "c0 c1 c2 c3 c4 c5 c6 c7 c8 c9 ca cb cc cd ce cf"},
		piece{932, "00 00 00 00 00 00 00 02"},
	)
	return p
}

// v7Info is what V7 says.
func v7Info() *fsinfo.Info {
	i := v1Info()
	i.Reservation = fsinfo.Reservation{ID: id(0xc0), Since: 2}
	return i
}

func wantDigest(t *testing.T, what string, p []byte, size int, digest string) {
	t.Helper()
	if len(p) != size {
		t.Errorf("%s in this test has %d bytes, want %d (ADR 0067 §13)", what, len(p), size)
	}
	if sum := sha256.Sum256(p); hex.EncodeToString(sum[:]) != digest {
		t.Errorf("the SHA-256 of %s in this test is %x, want %s (ADR 0067 §13)", what, sum, digest)
	}
}

func TestVectorV1(t *testing.T) {
	v1 := vectorV1()
	wantDigest(t, "V1", v1, 916, v1SHA256)
	wantDecode(t, "V1", v1, v1Info())
	wantEncode(t, "V1", v1Info(), v1)
}

func TestVectorV2(t *testing.T) {
	v2 := vectorV2()
	wantDigest(t, "V2", v2, 922, v2SHA256)
	want := v1Info()
	want.Level = 2
	want.Retained = []fsinfo.Root{{Epoch: 4, Time: 3, Version: 1}}
	wantDecode(t, "V2", v2, want)
}

func TestVectorV7(t *testing.T) {
	v7 := vectorV7()
	wantDigest(t, "V7", v7, 940, v7SHA256)
	wantDecode(t, "V7", v7, v7Info())
	wantEncode(t, "V7", v7Info(), v7)
}

// TestVectorV2AtLevelOne has each change of V2 but the level alone. At level 1 each
// is refused.
func TestVectorV2AtLevelOne(t *testing.T) {
	reserved := vectorV1()
	write(reserved, piece{35, "01"})
	wantDamaged(t, "V1 with the byte reservation of V2, and no reservation", reserved)

	record := vectorV1()
	write(record, piece{720, "10"})
	wantNewer(t, "V1 with the retained root of V2", record, 1)

	added := append(vectorV1(), 0xaa, 0xbb, 0xcc, 0xdd, 0xee, 0xff)
	wantDamaged(t, "V1 with the added bytes of V2", added)
}
