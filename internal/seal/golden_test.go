// The published vectors of the primitives, and the golden vectors of encrypted
// mode, written from ADR 0062 §14 without sight of the implementation.
//
// Each golden value is first derived by this test's own code (derive_test.go).
// strata is then compared by effect, as ADR 0062 §14 describes.
package seal_test

import (
	"bytes"
	"crypto/hkdf"
	"crypto/sha256"
	"encoding/hex"
	"strconv"
	"testing"

	"strata/internal/seal"
)

// span is seq(first, n) of ADR 0062 §14.
func span(first byte, n int) []byte {
	b := make([]byte, n)
	for i := range b {
		b[i] = first + byte(i)
	}
	return b
}

func checkHex(t *testing.T, what string, got []byte, want string) {
	t.Helper()
	if hex.EncodeToString(got) != want {
		t.Errorf("%s = %x, want %s (ADR 0062 §14)", what, got, want)
	}
}

func TestPrimitiveHMAC(t *testing.T) {
	for _, c := range []struct {
		name      string
		key, data []byte
		want      string
	}{
		{"1", bytes.Repeat([]byte{0x0b}, 20), []byte("Hi There"), "b0344c61d8db38535ca8afceaf0bf12b881dc200c9833da726e9376c2e32cff7"},
		{"2", []byte("Jefe"), []byte("what do ya want for nothing?"), "5bdcc146bf60754e6a042426089575c75a003f089d2739839dec58b964ec3843"},
		{"3", bytes.Repeat([]byte{0xaa}, 20), bytes.Repeat([]byte{0xdd}, 50), "773ea91e36800e46854db8ebd09181a72959098b3ef8c122d9635514ced565fe"},
	} {
		checkHex(t, "HMAC-SHA-256, RFC 4231 test case "+c.name, hmacOf(c.key, c.data), c.want)
	}
}

func TestPrimitiveHKDF(t *testing.T) {
	for _, c := range []struct {
		name            string
		ikm, salt, info []byte
		length          int
		prk, okm        string
	}{
		{
			"A.1", bytes.Repeat([]byte{0x0b}, 22), span(0x00, 13), span(0xf0, 10), 42,
			"077709362c2e32df0ddc3f0dc47bba6390b6c73bb50f9c3122ec844ad7c2b3e5",
			"3cb25f25faacd57a90434f64d0362f2a2d2d0a90cf1a5a4c5db02d56ecc4c5bf34007208d5b887185865",
		},
		{
			"A.2", span(0x00, 80), span(0x60, 80), span(0xb0, 80), 82,
			"06a6b88c5853361a06104c9ceb35b45cef760014904671014a193f40c15fc244",
			"b11e398dc80327a1c8e7f78c596a49344f012eda2d4efad8a050cc4c19afa97c59045a99cac7827271cb41c65e590e09da3275600c2f09b8367793a9aca3db71cc30c58179ec3e87c14c01d5c1f3434f1d87",
		},
		{
			"A.3", bytes.Repeat([]byte{0x0b}, 22), nil, nil, 42,
			"19ef24a32c717b167f33a91d6f648bdf96596776afdb6377ac434c1c293ccb04",
			"8da4e775a563c18f715f802a063c5a31b8a11f5c5ee1879ec3454e5f3c738d2d9d201395faa4b61a96c8",
		},
	} {
		prk, err := hkdf.Extract(sha256.New, c.ikm, c.salt)
		if err != nil {
			t.Errorf("RFC 5869 %s: Extract: %v, want PRK (ADR 0062 §14)", c.name, err)
			continue
		}
		checkHex(t, "PRK of RFC 5869 "+c.name, prk, c.prk)
		okm, err := hkdf.Expand(sha256.New, prk, string(c.info), c.length)
		if err != nil {
			t.Errorf("RFC 5869 %s: Expand: %v, want OKM (ADR 0062 §14)", c.name, err)
			continue
		}
		checkHex(t, "OKM of RFC 5869 "+c.name, okm, c.okm)
	}
}

func TestPrimitiveGCM(t *testing.T) {
	const zeroKey = "0000000000000000000000000000000000000000000000000000000000000000"
	const zeroIV = "000000000000000000000000"
	for _, c := range []struct {
		name, key, iv, plaintext, aad, ciphertext, tag string
	}{
		{"13", zeroKey, zeroIV, "", "", "", "530f8afbc74536b9a963b4f1c4cb738b"},
		{"14", zeroKey, zeroIV, "00000000000000000000000000000000", "", "cea7403d4d606b6e074ec5d3baf39d18", "d0d1c8a799996bf0265b98b5d48ab919"},
		{
			"16",
			"feffe9928665731c6d6a8f9467308308feffe9928665731c6d6a8f9467308308",
			"cafebabefacedbaddecaf888",
			"d9313225f88406e5a55909c5aff5269a86a7a9531534f7da2e4c303d8a318a721c3c0c95956809532fcf0e2449a6b525b16aedf5aa0de657ba637b39",
			"feedfacedeadbeeffeedfacedeadbeefabaddad2",
			"522dc1f099567d07f47f37a32a84427d643a8cdcbfe5c0c97598a2bd2555d1aa8cb08e48590dbb3da7b08b1056828838c5f61e6393ba7a0abcc9f662",
			"76fc6ece0f4e1768cddf8853bb2d551b",
		},
	} {
		what := "AES-256-GCM test case " + c.name
		aead := gcmOf(unhex(t, c.key))
		iv, plaintext, aad := unhex(t, c.iv), unhex(t, c.plaintext), unhex(t, c.aad)
		sealed := aead.Seal(nil, iv, plaintext, aad)
		checkHex(t, what, sealed, c.ciphertext+c.tag)
		opened, err := aead.Open(nil, iv, sealed, aad)
		if err != nil || !bytes.Equal(opened, plaintext) {
			t.Errorf("%s: Open = %x, %v, want the plaintext %x (ADR 0062 §14)", what, opened, err, plaintext)
		}
	}
}

// goldenPlaintexts are P0 and P1 of ADR 0062 §14.
var goldenPlaintexts = []struct {
	name      string
	plaintext []byte
}{
	{"P0", nil},
	{"P1", []byte("strata")},
}

// goldenLarge are the blocks of G5.
func goldenLarge() []struct {
	name      string
	kind      seal.Kind
	plaintext []byte
} {
	return []struct {
		name      string
		kind      seal.Kind
		plaintext []byte
	}{
		{"G5.P2.indirect", seal.KindIndirect, pat(65536)},
		{"G5.P3.data", seal.KindData, pat(1048576)},
	}
}

func TestDerivedKeysAreGolden(t *testing.T) {
	d := goldenKeys()
	checkHex(t, "G1.PRK", d.prk, golden(t, "G1.PRK"))
	checkHex(t, "G1.checkKey", d.check, golden(t, "G1.checkKey"))
	checkHex(t, "G1.fsinfoKey", d.fsinfo, golden(t, "G1.fsinfoKey"))
	checkHex(t, "G1.bodyKey", d.body, golden(t, "G1.bodyKey"))
	for _, k := range allKinds {
		name := "G1.nameKey." + kindWords[k]
		checkHex(t, name, d.names[k], golden(t, name))
	}

	d2 := deriveKeys(goldenKey(), seqID(0x40))
	checkHex(t, "G9.PRK", d2.prk, golden(t, "G9.PRK"))
	name := d2.nameOf(seal.KindData, []byte("strata"))
	checkHex(t, "G9.name", name[:], golden(t, "G9.name"))
}

func TestDerivedConfigIsGolden(t *testing.T) {
	object := keyedObject(goldenKey(), defaultChunk, goldenID())
	checkHex(t, "G2.object", object, g2Object)
	checkHex(t, "the check of G2.object", unhex(t, string(object[len(object)-65:len(object)-1])), golden(t, "G2.check"))
	sum := sha256.Sum256(object)
	checkHex(t, "G2.sha256", sum[:], golden(t, "G2.sha256"))
	if got := strconv.Itoa(len(object)); got != golden(t, "G2.len") {
		t.Errorf("G2.object has %s bytes, want G2.len %s (ADR 0062 §14)", got, golden(t, "G2.len"))
	}
}

func TestDerivedBlocksAreGolden(t *testing.T) {
	d := goldenKeys()
	for _, p := range goldenPlaintexts {
		for _, k := range allKinds {
			what := "G4." + p.name + "." + kindWords[k]
			name := d.nameOf(k, p.plaintext)
			checkHex(t, what+".name", name[:], golden(t, what+".name"))
			checkHex(t, what+".A", d.ad(k, name), golden(t, what+".A"))
			checkHex(t, what+".blockKey", d.blockKey(k, name), golden(t, what+".blockKey"))
			checkHex(t, what+".body", d.bodyOf(k, p.plaintext), golden(t, what+".body"))
		}
	}
	for _, c := range goldenLarge() {
		name := d.nameOf(c.kind, c.plaintext)
		body := d.bodyOf(c.kind, c.plaintext)
		if body[0] != 1 {
			t.Errorf("%s: the body begins with %d, want the block version 1 (ADR 0062 §14)", c.name, body[0])
		}
		sum := sha256.Sum256(body[1:])
		checkHex(t, c.name+".name", name[:], golden(t, c.name+".name"))
		checkHex(t, c.name+".blockKey", d.blockKey(c.kind, name), golden(t, c.name+".blockKey"))
		checkHex(t, c.name+".tag", body[len(body)-tagLen:], golden(t, c.name+".tag"))
		checkHex(t, c.name+".rest-sha256", sum[:], golden(t, c.name+".rest-sha256"))
	}
}

func TestDerivedFsinfoIsGolden(t *testing.T) {
	d := goldenKeys()
	r := span(0xc0, 32)
	header := keyedHeader(unhex(t, g2Object), goldenID())
	object := d.sealFsinfo(header, r, pat(300))
	checkHex(t, "G7.msgKey", d.msgKey(r), golden(t, "G7.msgKey"))
	checkHex(t, "G7.AD", append(bytes.Clone(header), r...), golden(t, "G7.AD"))
	checkHex(t, "G7.object", object, golden(t, "G7.object"))
	if got := strconv.Itoa(len(object)); got != golden(t, "G7.len") {
		t.Errorf("G7.object has %s bytes, want G7.len %s (ADR 0062 §14)", got, golden(t, "G7.len"))
	}
}

func TestDerivedG10IsGolden(t *testing.T) {
	d := goldenKeys()
	name := d.nameOf(seal.KindData, []byte("strata"))
	body := d.sealAs(seal.KindData, name, nil)
	checkHex(t, "G10.name", name[:], golden(t, "G10.name"))
	checkHex(t, "G10.body", body, golden(t, "G10.body"))
	opened, err := d.openAs(seal.KindData, name, body)
	if got := strconv.FormatBool(err == nil); got != golden(t, "G10.tag-passes") {
		t.Errorf("the tag of G10.body passes: %s (%v), want G10.tag-passes %s (ADR 0062 §14)", got, err, golden(t, "G10.tag-passes"))
	}
	if len(opened) != 0 {
		t.Errorf("G10.body holds the plaintext %x, want none (ADR 0062 §14)", opened)
	}
	if got := strconv.FormatBool(d.nameOf(seal.KindData, opened) == name); got != golden(t, "G10.name-matches") {
		t.Errorf("the name of G10's plaintext matches: %s, want G10.name-matches %s (ADR 0062 §14)", got, golden(t, "G10.name-matches"))
	}
}

func TestEncryptedGoldenConfig(t *testing.T) {
	want := seal.Config{Encrypted: true, Compression: seal.CompressionNone, MaxChunk: 1048576, ID: goldenID()}
	if got := g2Sealer(t).Config(); got != want {
		t.Errorf("Config() of the sealer of G2.object = %+v, want %+v (ADR 0062 §14)", got, want)
	}
}

func TestEncryptedGoldenBlocks(t *testing.T) {
	s := g2Sealer(t)
	for _, p := range goldenPlaintexts {
		for _, k := range allKinds {
			what := "G4." + p.name + "." + kindWords[k]
			want := unhexName(t, golden(t, what+".name"))
			name, err := s.Name(k, p.plaintext)
			if err != nil || name != want {
				t.Errorf("%s: Name = %x, %v, want %x (ADR 0062 §14)", what, name, err, want)
			}
			body, err := s.Seal(k, p.plaintext, want)
			if err != nil {
				t.Errorf("%s: Seal: %v, want a body (ADR 0062 §14)", what, err)
			}
			checkHex(t, what+".body from Seal", body, golden(t, what+".body"))
			checkOpens(t, what, s, k, want, unhex(t, golden(t, what+".body")), p.plaintext)
		}
	}
	for _, c := range goldenLarge() {
		want := unhexName(t, golden(t, c.name+".name"))
		name, err := s.Name(c.kind, c.plaintext)
		if err != nil || name != want {
			t.Errorf("%s: Name = %x, %v, want %x (ADR 0062 §14)", c.name, name, err, want)
		}
		body, err := s.Seal(c.kind, c.plaintext, want)
		if err != nil || len(body) != len(c.plaintext)+keyedExtra {
			t.Errorf("%s: Seal gave %d bytes, %v, want %d bytes (ADR 0062 §3)", c.name, len(body), err, len(c.plaintext)+keyedExtra)
			continue
		}
		if body[0] != 1 {
			t.Errorf("%s: the body from Seal begins with %d, want the block version 1 (ADR 0062 §14)", c.name, body[0])
		}
		sum := sha256.Sum256(body[1:])
		checkHex(t, c.name+".tag from Seal", body[len(body)-tagLen:], golden(t, c.name+".tag"))
		checkHex(t, c.name+".rest-sha256 from Seal", sum[:], golden(t, c.name+".rest-sha256"))
		checkOpens(t, c.name, s, c.kind, want, body, c.plaintext)
	}
}

func TestEncryptedGoldenFsinfo(t *testing.T) {
	checkFsinfoOpens(t, "G7.object", g2Sealer(t), unhex(t, golden(t, "G7.object")), pat(300))
}

func TestEncryptedGoldenNameOfTheSecondID(t *testing.T) {
	s := keyedSealer(t, defaultChunk, seqID(0x40))
	want := unhexName(t, golden(t, "G9.name"))
	if got, err := s.Name(seal.KindData, []byte("strata")); err != nil || got != want {
		t.Errorf("Name(data, P1) for id2 = %x, %v, want G9.name %x (ADR 0062 §14)", got, err, want)
	}
}

// Property 4 of ADR 0062 §14: the tag passes, and only the second check of the
// fetch can refuse the body.
func TestEncryptedOpenChecksTheNameAfterTheTag(t *testing.T) {
	s := g2Sealer(t)
	checkOpenRefused(t, "G10 (§3, step 3)", s, seal.KindData, unhexName(t, golden(t, "G10.name")), unhex(t, golden(t, "G10.body")), mCorrupt)

	d := goldenKeys()
	for _, k := range allKinds {
		name := d.nameOf(k, []byte("strata"))
		for _, other := range []string{"", "Strata", "another plaintext"} {
			body := d.sealAs(k, name, []byte(other))
			opened, err := d.openAs(k, name, body)
			if err != nil || string(opened) != other {
				t.Errorf("%v: this test's own GCM gives %q, %v, want %q, or the case shows nothing (ADR 0062 §14)", k, opened, err, other)
			}
			checkOpenRefused(t, k.String()+", "+strconv.Quote(other)+" under the name of P1 (§3, step 3)", s, k, name, body, mCorrupt)
		}
	}
}
