// Clean-room tests of the compression line of the configuration object and of the type
// Compression, written from ADR 0073 §6, §7, §14 and §16 and ADR 0062 §6, §10, §13 and
// §14 without sight of the implementation.
//
// They cover the properties 1 to 5 of ADR 0073 §16.
package seal_test

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"testing"

	"strata/internal/seal"
)

// compressionWords are the two words of ADR 0073 §6.
var compressionWords = []struct {
	c    seal.Compression
	word string
}{
	{seal.CompressionNone, "none"},
	{seal.CompressionDeflate, "deflate"},
}

// wordLines are the six lines before the check line, with this word.
func wordLines(encryption, word, maxChunk string, id [32]byte) []string {
	lines := configLines("3", encryption, maxChunk, idHex(id))
	lines[3] = "compression " + word + "\n"
	return lines
}

// withRightCheck joins lines and adds the check that is right for them: under K and id in
// an encrypted object, and the SHA-256 in a plain one (ADR 0062 §6).
func withRightCheck(encryption string, id [32]byte, lines ...string) []byte {
	if encryption != wordAES {
		return withCheck(lines...)
	}
	c := strings.Join(lines, "")
	return []byte(c + "check " + hex.EncodeToString(hmacOf(deriveKeys(goldenKey(), id).check, []byte(c))) + "\n")
}

// checkDamagedForAll gives object to all three functions that decode one.
func checkDamagedForAll(t *testing.T, what string, object []byte) {
	t.Helper()
	checkDamaged(t, what+" (ADR 0073 §6, §7)", object)
	checkUnlockKeyed(t, what+" (ADR 0073 §6, §7)", object, newKey(t, goldenKey()), mConfigDamaged)
}

// Property 1 of ADR 0073 §16: G2, G3, G11 and G12 of ADR 0062 §14.
func TestCompressionGoldenObjects(t *testing.T) {
	for _, g := range []struct {
		name        string
		encryption  string
		compression seal.Compression
		word        string
		check       string
		length      int
		sum         string
		object      string
	}{
		{
			"G2", wordAES, seal.CompressionNone, "none",
			"6524b77a47d4585a03bc0c438e9e47253b8ab0ecfec9f0eb529f17c85cd4ae10", 238,
			"f86551227f06b3434b7046f472e8b7208bbf603130370daf5f28df89b1151d5c", g2Object,
		},
		{
			"G3", wordNone, seal.CompressionNone, "none",
			"5f8190e59b258b6f08bddbe0da37be212cc49d0049ecd1cc57ac77b69d688203", 231,
			"c115fa7c11a5df691520efed07846e204f6abeeac2e63d4b7c29017db2941c7e", g3Object,
		},
		{
			"G11", wordAES, seal.CompressionDeflate, "deflate",
			"a8048d94194f2a2085d4caaf5c3913fee4e5fcc72c554bf42d80f89e7c65bca1", 241,
			"560f6ec1bbe07a58e386f35acedc57769c3c2d93d1aec4eccb8cda982a868950", "",
		},
		{
			"G12", wordNone, seal.CompressionDeflate, "deflate",
			"07c16357ff2065d862734f0ee0364988fb45734731b9655d5c2aac6598e64833", 234,
			"122034bdd108fa6d0b8e25263df7f87133133f6607ee13efcc6df9da4ae0f704", "",
		},
	} {
		object := []byte("strata filesystem configuration\n" +
			"format 3\n" +
			"encryption " + g.encryption + "\n" +
			"compression " + g.word + "\n" +
			"max-chunk 1048576\n" +
			"id a0a1a2a3a4a5a6a7a8a9aaabacadaeafb0b1b2b3b4b5b6b7b8b9babbbcbdbebf\n" +
			"check " + g.check + "\n")
		if len(object) != g.length {
			t.Errorf("%s has %d bytes, want %d (ADR 0062 §14, ADR 0073 §6)", g.name, len(object), g.length)
		}
		sum := sha256.Sum256(object)
		checkHex(t, g.name+".sha256", sum[:], g.sum)
		if g.object != "" {
			checkHex(t, g.name+".object", object, g.object)
		}
		if own := withRightCheck(g.encryption, goldenID(), wordLines(g.encryption, g.word, defaultChunk, goldenID())...); !bytes.Equal(own, object) {
			t.Errorf("this test builds %q, want %s %q (ADR 0062 §14)", own, g.name, object)
		}

		encrypted := g.encryption == wordAES
		cfg, err := seal.ReadUnverifiedConfig(object)
		if want := (seal.UnverifiedConfig{Encrypted: encrypted, Compression: g.compression, MaxChunk: 1048576, ID: goldenID()}); err != nil || cfg != want {
			t.Errorf("%s: ReadUnverifiedConfig = %+v, %v, want %+v (ADR 0073 §6, §14)", g.name, cfg, err, want)
		}
		var s seal.Sealer
		if encrypted {
			s = mustUnlockKeyed(t, object, newKey(t, goldenKey()))
		} else {
			s = mustUnlock(t, object)
		}
		if got, want := s.Config(), (seal.Config{Encrypted: encrypted, Compression: g.compression, MaxChunk: 1048576, ID: goldenID()}); got != want {
			t.Errorf("%s: Config() = %+v, want %+v (ADR 0073 §6, §14)", g.name, got, want)
		}
	}
}

// Property 1 of ADR 0073 §16 for the two constructors: the canonical form with each word.
func TestCompressionConstructors(t *testing.T) {
	for _, encrypted := range []bool{false, true} {
		for _, w := range compressionWords {
			for _, maxChunk := range []uint32{4096, 1048576} {
				what := fmt.Sprintf("a new object, encrypted %v, %s, max-chunk %d", encrypted, w.word, maxChunk)
				var object []byte
				var err error
				encryption := wordNone
				if encrypted {
					encryption = wordAES
					object, err = seal.NewKeyedConfig(maxChunk, w.c, newKey(t, goldenKey()))
				} else {
					object, err = seal.NewPlainConfig(maxChunk, w.c)
				}
				if err != nil {
					t.Errorf("%s: %v, want an object (ADR 0073 §14)", what, err)
					continue
				}
				var s seal.Sealer
				if encrypted {
					s = mustUnlockKeyed(t, object, newKey(t, goldenKey()))
				} else {
					s = mustUnlock(t, object)
				}
				got := s.Config()
				if want := (seal.Config{Encrypted: encrypted, Compression: w.c, MaxChunk: maxChunk, ID: got.ID}); got != want {
					t.Errorf("%s: Config() = %+v, want %+v (ADR 0073 §14)", what, got, want)
				}
				lines := wordLines(encryption, w.word, strconv.FormatUint(uint64(maxChunk), 10), got.ID)
				if want := withRightCheck(encryption, got.ID, lines...); !bytes.Equal(object, want) {
					t.Errorf("%s: the object is %q, want the canonical %q (ADR 0073 §6)", what, object, want)
				}
			}
		}
	}
}

// Property 2 of ADR 0073 §16 for the place of the line. The check is right each time.
func TestCompressionLineOutOfPlace(t *testing.T) {
	for _, encryption := range []string{wordNone, wordAES} {
		for i, w := range compressionWords {
			good := wordLines(encryption, w.word, defaultChunk, goldenID())
			own, other := good[3], "compression "+compressionWords[1-i].word+"\n"
			without := slices.Delete(slices.Clone(good), 3, 4)
			built := func(lines []string) []byte { return withRightCheck(encryption, goldenID(), lines...) }
			at := func(lines []string, i int, line string) []byte {
				return built(slices.Insert(slices.Clone(lines), i, line))
			}
			name := "encryption " + encryption + ", compression " + w.word

			checkDamagedForAll(t, name+", the line is missing", built(without))
			for i := range len(without) + 1 {
				if i != 3 {
					checkDamagedForAll(t, fmt.Sprintf("%s, moved to line %d", name, i+1), at(without, i, own))
				}
			}
			checkDamagedForAll(t, name+", moved behind the check", append(built(without), own...))
			for i := range len(good) + 1 {
				checkDamagedForAll(t, fmt.Sprintf("%s, and again as line %d", name, i+1), at(good, i, own))
				checkDamagedForAll(t, fmt.Sprintf("%s, and the other word as line %d", name, i+1), at(good, i, other))
			}
			checkDamagedForAll(t, name+", and again behind the check", append(built(good), own...))
		}
	}
}

// Property 2 of ADR 0073 §16 for the form of the line, with a check that is right.
func TestCompressionLineOfAnotherForm(t *testing.T) {
	for _, encryption := range []string{wordNone, wordAES} {
		for _, line := range []string{
			"compression \n", "compression\n", "\n",
			"compression None\n", "compression NONE\n", "compression nonE\n", "compression Deflate\n", "compression DEFLATE\n",
			"compression  none\n", "compression none \n", "compression no ne\n", "compression  deflate\n", "compression deflate \n",
			"compression none\t\n", "compression none\r\n", "compression none\x00\n", "compression none.\n", "compression \"none\"\n",
			"compression deflate-1\n", "compression deflate1\n", "compression def_late\n", "compression deflat\u00e9\n",
			"compression non\n", "compression deflat\n", "compression none,deflate\n", "compression 1\n", "compression 0\n",
			"Compression none\n", "compression=none\n", "compression\tnone\n", " compression none\n", "compress none\n",
		} {
			lines := wordLines(encryption, "none", defaultChunk, goldenID())
			lines[3] = line
			checkDamagedForAll(t, fmt.Sprintf("encryption %s, the line %q", encryption, line), withRightCheck(encryption, goldenID(), lines...))
		}
	}
}

// Property 3 of ADR 0073 §16. An unknown word is damage, and no error shows it (ADR 0062
// §13, invariant 12). It names the part, as ADR 0073 §14 says.
func TestCompressionUnknownWord(t *testing.T) {
	wantText := seal.ErrConfigDamaged.Error() + ": the compression line"
	for _, encryption := range []string{wordNone, wordAES} {
		for _, word := range []string{"zstd", "lz4", "gzip", "brotli", marker} {
			what := fmt.Sprintf("encryption %s, compression %q", encryption, word)
			object := withRightCheck(encryption, goldenID(), wordLines(encryption, word, defaultChunk, goldenID())...)
			checkDamagedForAll(t, what, object)

			readErr, unlockErr := readRefused(t, what, object)
			for _, c := range []struct {
				name string
				err  error
			}{
				{"ReadUnverifiedConfig", readErr},
				{"UnlockPlain", unlockErr},
				{"UnlockKeyed", unlockKeyedErr(t, what, object, newKey(t, goldenKey()))},
			} {
				checkRepeatsNothing(t, what+": "+c.name, c.err)
				if c.err != nil && strings.Contains(c.err.Error(), word) {
					t.Errorf("%s: %s says %q, want no word of the object (ADR 0073 §16, property 3)", what, c.name, c.err)
				}
				if c.err != nil && c.err.Error() != wantText {
					t.Errorf("%s: %s says %q, want %q (ADR 0073 §14)", what, c.name, c.err, wantText)
				}
			}
		}
	}
}

// Property 4 of ADR 0073 §16: the check covers the line.
func TestCompressionWordIsUnderTheCheck(t *testing.T) {
	for i, w := range compressionWords {
		to := compressionWords[1-i]
		swap := func(encryption string) []byte {
			object := string(withRightCheck(encryption, goldenID(), wordLines(encryption, w.word, defaultChunk, goldenID())...))
			return []byte(strings.Replace(object, "\ncompression "+w.word+"\n", "\ncompression "+to.word+"\n", 1))
		}
		what := "compression " + w.word + " changed to " + to.word

		checkDamagedForAll(t, "a plain object, "+what, swap(wordNone))

		object := swap(wordAES)
		what = "an encrypted object, " + what
		cfg, err := seal.ReadUnverifiedConfig(object)
		if err != nil || cfg.Compression != to.c {
			t.Errorf("%s: ReadUnverifiedConfig = %+v, %v, want compression %s, since it does not verify this check (ADR 0062 §13)", what, cfg, err, to.word)
		}
		_, err = seal.UnlockPlain(object)
		checkMatch(t, what+": UnlockPlain (ADR 0062 §10)", err, mKeyMissing)
		checkUnlockKeyed(t, what+" (ADR 0073 §16, property 4)", object, newKey(t, goldenKey()), mKeyMismatch)
	}
}

// Property 5 of ADR 0073 §16 for a Compression that is not valid.
func TestCompressionConstructorsRefuseAnInvalidOne(t *testing.T) {
	const zeroText = "seal: compression(0) is not a compression"
	const wrongChunk = 4097
	for _, f := range []struct {
		name string
		make func(maxChunk uint32, c seal.Compression) ([]byte, error)
	}{
		{"NewPlainConfig", seal.NewPlainConfig},
		{"NewKeyedConfig", func(maxChunk uint32, c seal.Compression) ([]byte, error) {
			return seal.NewKeyedConfig(maxChunk, c, newKey(t, goldenKey()))
		}},
	} {
		_, chunkErr := f.make(wrongChunk, seal.CompressionNone)
		if chunkErr == nil {
			t.Fatalf("%s accepts a max-chunk of %d (ADR 0062 §6)", f.name, wrongChunk)
		}
		for _, c := range []seal.Compression{0, 3} {
			what := fmt.Sprintf("%s with Compression(%d)", f.name, uint8(c))
			object, err := f.make(1048576, c)
			checkMatch(t, what+" (ADR 0073 §14)", err, mNothing)
			if object != nil {
				t.Errorf("%s gave %d bytes, want nil (ADR 0062 §13, invariant 14)", what, len(object))
			}
			if err != nil && c == 0 && err.Error() != zeroText {
				t.Errorf("%s says %q, want %q (ADR 0073 §14)", what, err, zeroText)
			}

			object, err = f.make(wrongChunk, c)
			if err == nil || err.Error() != chunkErr.Error() || object != nil {
				t.Errorf("%s and a wrong max-chunk = %d bytes, %v, want nil and %q, since the max-chunk is judged first (ADR 0073 §14)", what, len(object), err, chunkErr)
			}
		}
	}
}

// Property 5 of ADR 0073 §16 for the key, which is judged before the other arguments.
func TestCompressionKeyIsJudgedFirst(t *testing.T) {
	spent := newKey(t, goldenKey())
	mustDestroy(t, spent)
	for _, k := range []struct {
		name string
		key  *seal.Key
		want match
	}{
		{"a nil key", nil, mNoKey},
		{"the zero Key", new(seal.Key), mNoKey},
		{"a spent key", spent, mKeySpent},
	} {
		for _, maxChunk := range []uint32{1048576, 4097} {
			for _, c := range []seal.Compression{0, seal.CompressionNone, seal.CompressionDeflate, 3} {
				what := fmt.Sprintf("NewKeyedConfig(%d, Compression(%d)) with %s", maxChunk, uint8(c), k.name)
				object, err := seal.NewKeyedConfig(maxChunk, c, k.key)
				checkMatch(t, what+" (ADR 0073 §14)", err, k.want)
				if object != nil {
					t.Errorf("%s gave %d bytes, want nil (ADR 0062 §13, invariant 14)", what, len(object))
				}
			}
		}
	}
}

func TestCompressionValues(t *testing.T) {
	for _, v := range []struct {
		c     seal.Compression
		valid bool
		text  string
	}{
		{0, false, "compression(0)"},
		{1, true, "none"},
		{2, true, "deflate"},
		{3, false, "compression(3)"},
		{255, false, "compression(255)"},
	} {
		if got := v.c.Valid(); got != v.valid {
			t.Errorf("Compression(%d).Valid() = %v, want %v (ADR 0073 §14)", uint8(v.c), got, v.valid)
		}
		if got := v.c.String(); got != v.text {
			t.Errorf("Compression(%d).String() = %q, want %q (ADR 0073 §14)", uint8(v.c), got, v.text)
		}
	}
	if seal.CompressionNone != 1 || seal.CompressionDeflate != 2 {
		t.Errorf("CompressionNone and CompressionDeflate are %d and %d, want 1 and 2 (ADR 0073 §14)", uint8(seal.CompressionNone), uint8(seal.CompressionDeflate))
	}
}
