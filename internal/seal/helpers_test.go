// Clean-room helpers for the tests of internal/seal, written from ADR 0062 §3,
// §5, §6, §13 and §14 and ADR 0063 §2 without sight of the implementation.
//
// The golden vectors G2, G3, G6 and G8 are copied from ADR 0062 §14. Two
// programs that share no code with strata computed them.
//
// What this package's tests cover of the properties in ADR 0062 §14: the plain
// half of 1, 2, 3, 5, 15 and 16; of 8, only that UnlockPlain refuses an
// encrypted object; of 12, only what the plain sealer prints; and 17 but for the
// cap on a plain max-chunk, which ADR 0064 sets. PR P3 of ADR 0063 §16 brings
// the encrypted half.
package seal_test

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"testing"

	"strata/internal/policy"
	"strata/internal/seal"
)

// The golden vectors of ADR 0062 §14 that plain mode needs.
const g2Object = "7374726174612066696c6573797374656d20636f6e66696775726174696f6e0a666f726d617420330a656e6372797074696f6e206165732d3235362d67636d0a6d61782d6368756e6b20313034383537360a696420613061316132613361346135613661376138613961616162616361646165616662306231623262336234623562366237623862396261626262636264626562660a636865636b20653430666332643664366139303239393039313566353132633765626662313236656331383235353031306164626331353865323939626165666232323462300a"

const g2Len = 221

const g3Object = "7374726174612066696c6573797374656d20636f6e66696775726174696f6e0a666f726d617420330a656e6372797074696f6e206e6f6e650a6d61782d6368756e6b20313034383537360a696420613061316132613361346135613661376138613961616162616361646165616662306231623262336234623562366237623862396261626262636264626562660a636865636b20323537346439666633643663303231643330636233393336396234626237346339386633333765626336636332616464636235323338356332386432313063660a"

const g3Len = 214

const g3Check = "2574d9ff3d6c021d30cb39369b4bb74c98f337ebc6cc2addcb52385c28d210cf"

const g3SHA256 = "a1f17dea8bed3f802aa976981bb4715adad7d57120b72c882e39c83727313a60"

const g6P0Name = "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"

const g6P1Name = "82ba7e1f6f4171d3648bb4f785ca31992efe32df6e024acb5bccd297feb2f263"

const g6P2Name = "4b640d85ab3ba30fd02c9fc9db4a8928f416322ad27022ea58a65aaee68a4df2"

const g6P3Name = "631b84027d6b9e52b539c4e8373622d23032dfadc64d60af87339c9037e4f769"

const g8Object = "5346534900030100a0a1a2a3a4a5a6a7a8a9aaabacadaeafb0b1b2b3b4b5b6b7b8b9babbbcbdbebfa1f17dea8bed3f802aa976981bb4715adad7d57120b72c882e39c83727313a60000102030405060708090a0b0c0d0e0f101112131415161718191a1b1c1d1e1f202122232425262728292a2b2c2d2e2f303132333435363738393a3b3c3d3e3f404142434445464748494a4b4c4d4e4f505152535455565758595a5b5c5d5e5f606162636465666768696a6b6c6d6e6f707172737475767778797a7b7c7d7e7f808182838485868788898a8b8c8d8e8f909192939495969798999a9b9c9d9e9fa0a1a2a3a4a5a6a7a8a9aaabacadaeafb0b1b2b3b4b5b6b7b8b9babbbcbdbebfc0c1c2c3c4c5c6c7c8c9cacbcccdcecfd0d1d2d3d4d5d6d7d8d9dadbdcdddedfe0e1e2e3e4e5e6e7e8e9eaebecedeeeff0f1f2f3f4f5f6f7f8f9fa000102030405060708090a0b0c0d0e0f101112131415161718191a1b1c1d1e1f202122232425262728292a2b2c2d2e2f30b59770ed80e53d6899c3c6c9c93ec8651649b0b9190dee53a4cd660d02ae7889"

const g8Len = 404

// The words and sizes of ADR 0062 §3, §5 and §6.
const lineOne = "strata filesystem configuration\n"

const wordNone = "none"

const wordAES = "aes-256-gcm"

const defaultChunk = "1048576"

const metaLimit = 65536

const fsinfoLeast = 104

// marker is text that no error may repeat (ADR 0062 §13, invariant 12). It holds
// an escape sequence, which would colour an operator's terminal.
const marker = "MARKER\x1b[31m"

var allKinds = []seal.Kind{seal.KindData, seal.KindIndirect, seal.KindInodeFile, seal.KindDirent}

var invalidKinds = []seal.Kind{0, 5, 255}

// pat is pat(n) of ADR 0062 §14.
func pat(n int) []byte {
	b := make([]byte, n)
	for i := range b {
		b[i] = byte(i % 251)
	}
	return b
}

// seqID is seq(first, 32) of ADR 0062 §14.
func seqID(first byte) [32]byte {
	var id [32]byte
	for i := range id {
		id[i] = first + byte(i)
	}
	return id
}

// goldenID is the id of the golden vectors.
func goldenID() [32]byte { return seqID(0xa0) }

func idHex(id [32]byte) string { return hex.EncodeToString(id[:]) }

func unhex(t testing.TB, s string) []byte {
	t.Helper()
	b, err := hex.DecodeString(s)
	if err != nil {
		t.Fatalf("a golden vector in this test is not hex: %v", err)
	}
	return b
}

func unhexName(t testing.TB, s string) seal.Name {
	t.Helper()
	b := unhex(t, s)
	if len(b) != 32 {
		t.Fatalf("a golden name in this test has %d bytes, want 32", len(b))
	}
	return seal.Name(b)
}

// plainName is the name that ADR 0062 §3 gives a plaintext in plain mode.
func plainName(p []byte) seal.Name { return seal.Name(sha256.Sum256(p)) }

// configLines returns the five lines before the check line, each with its LF.
func configLines(format, encryption, maxChunk, id string) []string {
	return []string{
		lineOne,
		"format " + format + "\n",
		"encryption " + encryption + "\n",
		"max-chunk " + maxChunk + "\n",
		"id " + id + "\n",
	}
}

// withCheck joins lines and adds a check line with the SHA-256 of all of them.
// That is the right check of a plain object, and some valid hex for an encrypted
// one (ADR 0062 §6).
func withCheck(lines ...string) []byte {
	c := strings.Join(lines, "")
	sum := sha256.Sum256([]byte(c))
	return []byte(c + "check " + hex.EncodeToString(sum[:]) + "\n")
}

// configObject returns a canonical object of format 3.
func configObject(encryption, maxChunk string, id [32]byte) []byte {
	return withCheck(configLines("3", encryption, maxChunk, idHex(id))...)
}

// encryptedObject returns a canonical encrypted object with the given check.
func encryptedObject(maxChunk string, id [32]byte, check string) []byte {
	lines := configLines("3", wordAES, maxChunk, idHex(id))
	return []byte(strings.Join(lines, "") + "check " + check + "\n")
}

func mustUnlock(t testing.TB, object []byte) seal.Sealer {
	t.Helper()
	s, err := seal.UnlockPlain(object)
	if err != nil {
		t.Fatalf("UnlockPlain of a valid plain object: %v, want a sealer (ADR 0062 §6)", err)
	}
	if s == nil {
		t.Fatal("UnlockPlain gave no error and a nil Sealer, want a sealer (ADR 0062 §13)")
	}
	return s
}

func g3Sealer(t testing.TB) seal.Sealer {
	t.Helper()
	return mustUnlock(t, unhex(t, g3Object))
}

func mustSealFsinfo(t testing.TB, s seal.Sealer, payload []byte) []byte {
	t.Helper()
	object, err := s.SealFsinfo(payload)
	if err != nil {
		t.Fatalf("SealFsinfo of %d bytes: %v, want an object (ADR 0062 §5)", len(payload), err)
	}
	return object
}

// match is the set of exported errors that an error matches.
type match uint

const (
	mCorrupt match = 1 << iota
	mOtherConfig
	mConfigDamaged
	mNameMismatch
	mUnknownFormat
	mKeyMissing
)

// mNothing is the answer to a wrong argument (ADR 0062 §13, invariant 11).
const mNothing match = 0

func (m match) String() string {
	if m == mNothing {
		return "no exported error"
	}
	var names []string
	for i, name := range []string{
		"ErrCorrupt", "ErrOtherConfig", "ErrConfigDamaged",
		"ErrNameMismatch", "*UnknownFormatError", "policy.ErrKeyMissing",
	} {
		if m&(1<<i) != 0 {
			names = append(names, name)
		}
	}
	return "exactly " + strings.Join(names, " and ")
}

func matchOf(err error) match {
	var m match
	for i, target := range []error{
		seal.ErrCorrupt, seal.ErrOtherConfig, seal.ErrConfigDamaged, seal.ErrNameMismatch,
	} {
		if errors.Is(err, target) {
			m |= 1 << i
		}
	}
	var unknown *seal.UnknownFormatError
	if errors.As(err, &unknown) {
		m |= mUnknownFormat
	}
	if errors.Is(err, policy.ErrKeyMissing) {
		m |= mKeyMissing
	}
	return m
}

// checkMatch reports an error that is nil, or that matches more or less than want.
func checkMatch(t testing.TB, what string, err error, want match) {
	t.Helper()
	if err == nil {
		t.Errorf("%s: got no error, want one that matches %v (ADR 0062 §13)", what, want)
		return
	}
	if got := matchOf(err); got != want {
		t.Errorf("%s: %q matches %v, want %v (ADR 0062 §13)", what, err, got, want)
	}
}

// formatText is the text that ADR 0062 §13 pins for UnknownFormatError.
func formatText(format uint64) string {
	return fmt.Sprintf("it says bucket format %d, and this build reads only format 3; nothing in it is verified yet, so it may also have been altered", format)
}

// checkUnknownFormat reports an error that is not UnknownFormatError alone, with
// this number and the pinned text.
func checkUnknownFormat(t testing.TB, what string, err error, format uint64) {
	t.Helper()
	checkMatch(t, what, err, mUnknownFormat)
	var unknown *seal.UnknownFormatError
	if !errors.As(err, &unknown) {
		return
	}
	if unknown.Format != format {
		t.Errorf("%s: the error names format %d, want %d (ADR 0062 §6)", what, unknown.Format, format)
	}
	if !strings.Contains(err.Error(), formatText(format)) {
		t.Errorf("%s: the error says %q, want it to hold %q (ADR 0062 §13)", what, err, formatText(format))
	}
}

// idForms returns the ways that a print of id could look, each from its first
// bytes, so that a print that is cut short is found too.
func idForms(id [32]byte) []string {
	list := func(format, sep string) string {
		var parts []string
		for _, b := range id[:8] {
			parts = append(parts, fmt.Sprintf(format, b))
		}
		return strings.Join(parts, sep)
	}
	return []string{
		string(id[:8]),
		hex.EncodeToString(id[:8]),
		strings.ToUpper(hex.EncodeToString(id[:8])),
		base64.StdEncoding.EncodeToString(id[:9]),
		base64.URLEncoding.EncodeToString(id[:9]),
		list("%d", " "),
		list("%d", ","),
		list("%d", ", "),
		list("0x%x", ", "),
		list("%x", " "),
	}
}

// checkHoldsNoID reports text that shows id.
func checkHoldsNoID(t testing.TB, what, text string, id [32]byte) {
	t.Helper()
	for _, form := range idForms(id) {
		if strings.Contains(text, form) {
			t.Errorf("%s: %q holds the id as %q, want no byte of it (ADR 0062 §13)", what, text, form)
		}
	}
}

// checkRepeatsNothing reports an error whose text holds the marker, an escape
// byte or the golden id (ADR 0062 §13, invariant 12).
func checkRepeatsNothing(t testing.TB, what string, err error) {
	t.Helper()
	if err == nil {
		t.Errorf("%s: got no error, want a refusal (ADR 0062 §6)", what)
		return
	}
	text := err.Error()
	if strings.Contains(text, "MARKER") {
		t.Errorf("%s: the error %q repeats the marker, want no byte of the object (ADR 0062 §13, invariant 12)", what, text)
	}
	if strings.Contains(text, "\x1b") {
		t.Errorf("%s: the error %q holds an escape byte, want no byte of the object (ADR 0062 §13, invariant 12)", what, text)
	}
	checkHoldsNoID(t, what, text, goldenID())
}

// putFormat writes a format number into an fsinfo object (ADR 0062 §5).
func putFormat(object []byte, format uint16) {
	binary.BigEndian.PutUint16(object[4:6], format)
}

// fixDigest makes the digest of a plain fsinfo object right again (ADR 0062 §5).
func fixDigest(object []byte) {
	end := len(object) - sha256.Size
	sum := sha256.Sum256(object[:end])
	copy(object[end:], sum[:])
}
