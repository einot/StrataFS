// Clean-room tests of the configuration object, written from ADR 0062 §6, §10,
// §13 and §14, ADR 0063 §16 and ADR 0064 §9 without sight of the implementation.
//
// They cover property 17 of ADR 0062 §14, with the cap of ADR 0064 §9 on the
// max-chunk of a plain object, the part of property 3 about strata-config in
// plain mode, and of property 8 that UnlockPlain refuses an encrypted object.
// compression_test.go has the tests of the compression line.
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

// readRefused gives object to both readers. It checks the zero value beside each
// error, and returns the errors.
func readRefused(t *testing.T, what string, object []byte) (readErr, unlockErr error) {
	t.Helper()
	cfg, readErr := seal.ReadUnverifiedConfig(object)
	if readErr != nil && cfg != (seal.UnverifiedConfig{}) {
		t.Errorf("%s: ReadUnverifiedConfig gave %+v beside an error, want the zero value (ADR 0062 §13, invariant 14)", what, cfg)
	}
	s, unlockErr := seal.UnlockPlain(object)
	if unlockErr != nil && s != nil {
		t.Errorf("%s: UnlockPlain gave a Sealer beside an error, want nil (ADR 0062 §13, invariant 14)", what)
	}
	return readErr, unlockErr
}

func checkDamaged(t *testing.T, what string, object []byte) {
	t.Helper()
	readErr, unlockErr := readRefused(t, what, object)
	checkMatch(t, what+": ReadUnverifiedConfig (§6)", readErr, mConfigDamaged)
	checkMatch(t, what+": UnlockPlain (§6)", unlockErr, mConfigDamaged)
}

func checkOtherFormat(t *testing.T, what string, object []byte, format uint64) {
	t.Helper()
	readErr, unlockErr := readRefused(t, what, object)
	checkUnknownFormat(t, what+": ReadUnverifiedConfig", readErr, format)
	checkUnknownFormat(t, what+": UnlockPlain", unlockErr, format)
}

// checkPlainAccepted checks what both readers say of a valid plain object.
func checkPlainAccepted(t *testing.T, what string, object []byte, maxChunk uint32, id [32]byte) {
	t.Helper()
	cfg, err := seal.ReadUnverifiedConfig(object)
	if err != nil {
		t.Errorf("%s: ReadUnverifiedConfig: %v, want no error (ADR 0062 §6)", what, err)
	} else if want := (seal.UnverifiedConfig{Encrypted: false, Compression: seal.CompressionNone, MaxChunk: maxChunk, ID: id}); cfg != want {
		t.Errorf("%s: ReadUnverifiedConfig = %+v, want %+v (ADR 0062 §6)", what, cfg, want)
	}
	s := mustUnlock(t, object)
	if got, want := s.Config(), (seal.Config{Encrypted: false, Compression: seal.CompressionNone, MaxChunk: maxChunk, ID: id}); got != want {
		t.Errorf("%s: Config() = %+v, want %+v (ADR 0062 §6)", what, got, want)
	}
	if got, want := s.MaxBody(seal.KindData), int64(maxChunk)+1; got != want {
		t.Errorf("%s: MaxBody(data) = %d, want the max-chunk and the version byte, %d (ADR 0062 §6, §13, ADR 0073 §3)", what, got, want)
	}
}

// checkEncryptedDecodes checks what both readers say of an encrypted object that
// decodes. Neither verifies its check.
func checkEncryptedDecodes(t *testing.T, what string, object []byte, maxChunk uint32, id [32]byte) {
	t.Helper()
	cfg, err := seal.ReadUnverifiedConfig(object)
	if err != nil {
		t.Errorf("%s: ReadUnverifiedConfig: %v, want no error, since it does not verify this check (ADR 0062 §13)", what, err)
	} else if want := (seal.UnverifiedConfig{Encrypted: true, Compression: seal.CompressionNone, MaxChunk: maxChunk, ID: id}); cfg != want {
		t.Errorf("%s: ReadUnverifiedConfig = %+v, want %+v (ADR 0062 §6)", what, cfg, want)
	}
	s, err := seal.UnlockPlain(object)
	checkMatch(t, what+": UnlockPlain (§10, ADR 0063 §16)", err, mKeyMissing)
	if s != nil {
		t.Errorf("%s: UnlockPlain gave a Sealer for an encrypted object, want nil (ADR 0062 §10)", what)
	}
}

// The other tests build objects with these helpers, so the helpers are checked
// against the golden vector first.
func TestConfigHelperBuildsTheGoldenObject(t *testing.T) {
	golden := unhex(t, g3Object)
	if got := configObject(wordNone, defaultChunk, goldenID()); !bytes.Equal(got, golden) {
		t.Errorf("the helper builds %q, want G3.object %q (ADR 0062 §14)", got, golden)
	}
	if !strings.HasSuffix(string(golden), "check "+g3Check+"\n") {
		t.Errorf("G3.object %q does not end with G3.check (ADR 0062 §14)", golden)
	}
	if sum := sha256.Sum256(golden); hex.EncodeToString(sum[:]) != g3SHA256 {
		t.Errorf("SHA-256 of G3.object is %x, want G3.sha256 %s (ADR 0062 §14)", sum, g3SHA256)
	}
}

func TestConfigNames(t *testing.T) {
	if seal.ConfigObjectKey != "strata-config" {
		t.Errorf("ConfigObjectKey = %q, want %q (ADR 0062 §6)", seal.ConfigObjectKey, "strata-config")
	}
	if seal.MaxConfigObject != 1024 {
		t.Errorf("MaxConfigObject = %d, want 1024 (ADR 0062 §6)", seal.MaxConfigObject)
	}
}

func TestConfigGoldenPlainObject(t *testing.T) {
	object := unhex(t, g3Object)
	if len(object) != g3Len {
		t.Errorf("G3.object has %d bytes, want G3.len %d (ADR 0062 §14)", len(object), g3Len)
	}
	checkPlainAccepted(t, "G3.object", object, 1048576, goldenID())
}

func TestNewPlainConfig(t *testing.T) {
	for _, maxChunk := range []uint32{4096, 5120, 1048576, 16777216} {
		what := fmt.Sprintf("NewPlainConfig(%d)", maxChunk)
		var ids [2][32]byte
		for i := range ids {
			object, err := seal.NewPlainConfig(maxChunk, seal.CompressionNone)
			if err != nil {
				t.Fatalf("%s: %v, want an object (ADR 0062 §6)", what, err)
			}
			cfg, err := seal.ReadUnverifiedConfig(object)
			if err != nil {
				t.Fatalf("%s: ReadUnverifiedConfig refuses what it made: %v (ADR 0062 §6)", what, err)
			}
			ids[i] = cfg.ID
			want := configObject(wordNone, strconv.FormatUint(uint64(maxChunk), 10), cfg.ID)
			if !bytes.Equal(object, want) {
				t.Errorf("%s = %q, want the canonical %q (ADR 0062 §6)", what, object, want)
			}
			checkPlainAccepted(t, what, object, maxChunk, cfg.ID)
			if cfg.ID == ([32]byte{}) {
				t.Errorf("%s: the id is 32 zero bytes, want a drawn one (ADR 0062 §13)", what)
			}
		}
		if ids[0] == ids[1] {
			t.Errorf("%s: two calls gave one id, want a new one each time (ADR 0062 §13)", what)
		}
	}
}

// 16778240 is the first multiple of 1,024 above the cap of ADR 0064 §9. Of the
// values above the cap, only it and 4294966272 show the cap: 16777217 is refused
// without it too, because it is not a multiple of 1,024.
func TestNewPlainConfigRefusesABadMaxChunk(t *testing.T) {
	for _, maxChunk := range []uint32{
		0, 1, 1024, 3072, 4095, 4097, 16777217, 16778240, 4294966272, 4294967295,
	} {
		what := fmt.Sprintf("NewPlainConfig(%d) (§13, invariant 11)", maxChunk)
		object, err := seal.NewPlainConfig(maxChunk, seal.CompressionNone)
		checkMatch(t, what, err, mNothing)
		if object != nil {
			t.Errorf("%s: gave %d bytes, want nil (ADR 0062 §13, invariant 14)", what, len(object))
		}
	}
}

// ADR 0064, "The test surface", pins this text.
func TestNewPlainConfigErrorText(t *testing.T) {
	const want = "seal: max-chunk 16778240 is not a multiple of 1024 from 4096 to 16777216"
	_, err := seal.NewPlainConfig(16778240, seal.CompressionNone)
	if err == nil {
		t.Fatal("NewPlainConfig(16778240): got no error, want a refusal (ADR 0064 §9)")
	}
	if got := err.Error(); got != want {
		t.Errorf("NewPlainConfig(16778240) says %q, want %q (ADR 0064, the test surface)", got, want)
	}
}

func TestConfigEncryptedObjectNeedsAKey(t *testing.T) {
	golden := unhex(t, g2Object)
	if len(golden) != g2Len {
		t.Errorf("G2.object has %d bytes, want G2.len %d (ADR 0062 §14)", len(golden), g2Len)
	}
	checkEncryptedDecodes(t, "G2.object", golden, 1048576, goldenID())
	other := encryptedObject(defaultChunk, goldenID(), strings.Repeat("5a", 32))
	checkEncryptedDecodes(t, "an encrypted object with another check", other, 1048576, goldenID())
}

// §10: the steps of §6 come before the policy.
func TestConfigDamagedEncryptedObjectIsDamagedFirst(t *testing.T) {
	golden := string(unhex(t, g2Object))
	for _, c := range []struct{ name, object string }{
		{"no last line feed", golden[:len(golden)-1]},
		{"max-chunk 1048577", strings.Replace(golden, "1048576", "1048577", 1)},
		{"upper-case id", strings.Replace(golden, idHex(goldenID()), strings.ToUpper(idHex(goldenID())), 1)},
		{"a check that is not hex", golden[:len(golden)-2] + "g\n"},
	} {
		checkDamaged(t, "G2.object with "+c.name, []byte(c.object))
	}
}

func TestConfigEveryBitOfThePlainObject(t *testing.T) {
	golden := unhex(t, g3Object)
	digit := len(lineOne) + len("format ")
	if golden[digit] != '3' {
		t.Fatalf("byte %d of G3.object is %q, want the format's digit 3 (ADR 0062 §6)", digit, golden[digit])
	}
	formats := 0
	for i := range golden {
		for bit := range 8 {
			object := bytes.Clone(golden)
			object[i] ^= 1 << bit
			what := fmt.Sprintf("G3.object with bit %d of byte %d changed", bit, i)
			if i == digit && object[i] >= '0' && object[i] <= '9' {
				formats++
				checkOtherFormat(t, what, object, uint64(object[i]-'0'))
				continue
			}
			checkDamaged(t, what, object)
		}
	}
	if formats != 3 {
		t.Errorf("%d changes gave another digit, want 3: 1, 2 and 7 (ADR 0062 §6)", formats)
	}
}

func TestConfigEveryBitOfTheEncryptedObject(t *testing.T) {
	golden := unhex(t, g2Object)
	for i := range golden {
		for bit := range 8 {
			object := bytes.Clone(golden)
			object[i] ^= 1 << bit
			if s, err := seal.UnlockPlain(object); s != nil || err == nil {
				t.Errorf("UnlockPlain of G2.object with bit %d of byte %d changed: Sealer nil %t, error %v; want nil and an error (ADR 0062 §6, §10)",
					bit, i, s == nil, err)
			}
		}
	}
}

func TestUnknownFormatErrorText(t *testing.T) {
	const want = "it says bucket format 4, and this build reads only format 3; nothing in it is verified yet, so it may also have been altered"
	if got := (&seal.UnknownFormatError{Format: 4}).Error(); got != want {
		t.Errorf("UnknownFormatError{4} says %q, want %q (ADR 0062 §13)", got, want)
	}
}

func TestConfigOfAnotherFormat(t *testing.T) {
	for _, format := range []uint64{0, 1, 2, 4, 10, 4294967296, 4294967299, 9999999999} {
		text := strconv.FormatUint(format, 10)
		for _, encryption := range []string{wordNone, wordAES} {
			object := withCheck(configLines(text, encryption, defaultChunk, idHex(goldenID()))...)
			checkOtherFormat(t, "format "+text+", encryption "+encryption, object, format)
		}
	}
	for _, c := range []struct{ name, rest string }{
		{"nothing", ""},
		{"garbage", "\x00\xffgarbage\r\n\n format 3"},
		{"a damaged object of format 3", "encryption None\nmax-chunk 0\n"},
	} {
		checkOtherFormat(t, "format 4 and then "+c.name, []byte(lineOne+"format 4\n"+c.rest), 4)
	}
}

func TestConfigThatDoesNotBeginRight(t *testing.T) {
	for _, format := range []string{"00", "03", "+3", "-3", " 3", "3 ", "", "x", "10000000000"} {
		object := withCheck(configLines(format, wordNone, defaultChunk, idHex(goldenID()))...)
		checkDamaged(t, fmt.Sprintf("format %q", format), object)
	}
	checkDamaged(t, "format 4 with no line feed", []byte(lineOne+"format 4"))
	checkDamaged(t, "a wrong first line before format 4", []byte("strata filesystem Configuration\nformat 4\n"))
	checkDamaged(t, "format 4 with no first line", []byte("format 4\n"))
	checkDamaged(t, "a nil object", nil)
	checkDamaged(t, "an empty object", []byte{})
}

func TestConfigLength(t *testing.T) {
	start := lineOne + "format 4\n"
	padded := func(n int) []byte { return []byte(start + strings.Repeat("x", n-len(start))) }
	checkOtherFormat(t, "1024 bytes that say format 4", padded(1024), 4)
	checkDamaged(t, "1025 bytes that say format 4", padded(1025))

	for _, golden := range [][]byte{unhex(t, g3Object), unhex(t, g2Object)} {
		for _, extra := range []int{1, 1024 - len(golden), 1025 - len(golden)} {
			longer := append(bytes.Clone(golden), bytes.Repeat([]byte{0}, extra)...)
			checkDamaged(t, fmt.Sprintf("a valid object of %d bytes with %d zero bytes added", len(golden), extra), longer)
		}
	}
}

type badConfig struct {
	name   string
	object []byte
}

// nonCanonical returns wrong forms of a valid object. The check of each is right
// for the bytes before it, so that only the form is wrong.
func nonCanonical(encryption string) []badConfig {
	good := configLines("3", encryption, defaultChunk, idHex(goldenID()))
	valid := string(withCheck(good...))
	checkLine := valid[len(strings.Join(good, "")):]

	var bad []badConfig
	add := func(name string, object []byte) { bad = append(bad, badConfig{name, object}) }
	with := func(i int, line string) []byte {
		lines := slices.Clone(good)
		lines[i] = line
		return withCheck(lines...)
	}

	for _, n := range []string{
		"0", "4095", "4097", "3072", "04096", "+4096", "-4096", " 4096", "4096 ",
		"4_096", "0x1000", "", "4294967296", "99999999999999999999",
	} {
		add(fmt.Sprintf("max-chunk %q", n), with(4, "max-chunk "+n+"\n"))
	}

	id := idHex(goldenID())
	add("upper-case hex in id", with(5, "id "+strings.ToUpper(id)+"\n"))
	add("an id one digit short", with(5, "id "+id[:63]+"\n"))
	add("an id one digit long", with(5, "id "+id+"0\n"))
	add("upper-case hex in check", []byte(strings.Join(good, "")+"check "+strings.ToUpper(checkLine[len("check "):])))
	add("a check one digit short", []byte(valid[:len(valid)-2]+"\n"))
	add("a check one digit long", []byte(valid[:len(valid)-1]+"0\n"))

	for _, word := range []string{"aes-128-gcm", "None", ""} {
		add(fmt.Sprintf("encryption %q", word), with(2, "encryption "+word+"\n"))
	}

	crlf := make([]string, len(good))
	for i, line := range good {
		crlf[i] = strings.TrimSuffix(line, "\n") + "\r\n"
		add(fmt.Sprintf("CRLF after line %d", i+1), with(i, crlf[i]))
	}
	add("CRLF after line 7", []byte(valid[:len(valid)-1]+"\r\n"))
	all := string(withCheck(crlf...))
	add("CRLF after every line", []byte(all[:len(all)-1]+"\r\n"))

	add("no last line feed", []byte(valid[:len(valid)-1]))
	add("an extra last line feed", []byte(valid+"\n"))
	for i := range len(good) + 1 {
		add(fmt.Sprintf("an empty line before line %d", i+1), withCheck(slices.Insert(slices.Clone(good), i, "\n")...))
	}
	for i, line := range good {
		add(fmt.Sprintf("line %d repeated", i+1), withCheck(slices.Insert(slices.Clone(good), i, line)...))
		add(fmt.Sprintf("line %d left out", i+1), withCheck(slices.Delete(slices.Clone(good), i, i+1)...))
	}
	add("line 7 repeated", []byte(valid+checkLine))
	add("a second check line that covers the first", withCheck(valid))
	add("line 7 left out", []byte(strings.Join(good, "")))

	for i := range len(good) - 1 {
		lines := slices.Clone(good)
		lines[i], lines[i+1] = lines[i+1], lines[i]
		add(fmt.Sprintf("lines %d and %d swapped", i+1, i+2), withCheck(lines...))
	}
	add("lines 6 and 7 swapped", append(withCheck(good[:5]...), good[5]...))
	return bad
}

func TestConfigThatIsNotCanonical(t *testing.T) {
	for _, encryption := range []string{wordNone, wordAES} {
		for _, c := range nonCanonical(encryption) {
			checkDamaged(t, "encryption "+encryption+", "+c.name, c.object)
		}
	}
}

// The upper end depends on the mode: 4294966272 in an encrypted object (ADR 0062
// §6), and the cap of 16777216 in a plain one (ADR 0064 §9). The check of each
// plain object here is right, so only its max-chunk can make it damaged.
func TestConfigUpperEndOfMaxChunk(t *testing.T) {
	const top uint32 = 4294966272
	checkEncryptedDecodes(t, "max-chunk 4294966272", configObject(wordAES, "4294966272", goldenID()), top, goldenID())
	checkEncryptedDecodes(t, "max-chunk 16778240", configObject(wordAES, "16778240", goldenID()), 16778240, goldenID())
	checkEncryptedDecodes(t, "max-chunk 4096", configObject(wordAES, "4096", goldenID()), 4096, goldenID())
	for _, n := range []string{"4294966273", "4294967296"} {
		checkDamaged(t, "encrypted, max-chunk "+n, configObject(wordAES, n, goldenID()))
	}

	checkPlainAccepted(t, "plain, max-chunk 16777216", configObject(wordNone, "16777216", goldenID()), 16777216, goldenID())
	for _, n := range []string{"16778240", "4294966272"} {
		checkDamaged(t, "plain, max-chunk "+n, configObject(wordNone, n, goldenID()))
	}
}

func TestConfigPlainCheckIsVerified(t *testing.T) {
	good := strings.Join(configLines("3", wordNone, defaultChunk, idHex(goldenID())), "")
	for _, check := range []string{strings.Repeat("0", 64), strings.Repeat("5a", 32)} {
		checkDamaged(t, "a plain object with the check "+check, []byte(good+"check "+check+"\n"))
	}
}

func TestConfigErrorsRepeatNothing(t *testing.T) {
	id := idHex(goldenID())
	long := marker + strings.Repeat("0", 64-len(marker))
	body := strings.Join(configLines("3", wordNone, defaultChunk, id), "")
	withFirst := configLines("3", wordNone, defaultChunk, id)
	withFirst[0] = marker + "\n"
	afterFour := configLines("4", wordNone, defaultChunk, id)
	afterFour[2] = marker + "\n"

	for _, c := range []badConfig{
		{"the first line", withCheck(withFirst...)},
		{"the format", withCheck(configLines(marker, wordNone, defaultChunk, id)...)},
		{"the format, after its number", withCheck(configLines("3"+marker, wordNone, defaultChunk, id)...)},
		{"the lines after format 4", withCheck(afterFour...)},
		{"the encryption", withCheck(configLines("3", marker, defaultChunk, id)...)},
		{"max-chunk", withCheck(configLines("3", wordNone, marker, id)...)},
		{"the id, beside the right one", withCheck(configLines("3", wordNone, defaultChunk, marker+id)...)},
		{"the id, at its right length", withCheck(configLines("3", wordNone, defaultChunk, long)...)},
		{"the check", []byte(body + "check " + marker + "\n")},
		{"the check, at its right length", []byte(body + "check " + long + "\n")},
	} {
		readErr, unlockErr := readRefused(t, "a marker in "+c.name, c.object)
		checkRepeatsNothing(t, "ReadUnverifiedConfig, a marker in "+c.name, readErr)
		checkRepeatsNothing(t, "UnlockPlain, a marker in "+c.name, unlockErr)
	}
	_, err := seal.UnlockPlain(unhex(t, g2Object))
	checkRepeatsNothing(t, "UnlockPlain of an encrypted object", err)
}
