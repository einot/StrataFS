// Clean-room helpers for the tests of internal/seal, written from ADR 0062 §3,
// §5, §6, §13 and §14 and ADR 0063 §2 without sight of the implementation.
//
// The golden vectors are copied from ADR 0062 §14. Two programs that share no
// code with strata computed them.
//
// What this package's tests cover of the properties in ADR 0062 §14:
//   - 1 to 7, 13, 15, 16 and 24, in both modes where both have them;
//   - of 8, the refusals at UnlockPlain and UnlockKeyed;
//   - 12, but for the logs;
//   - 17, at UnlockPlain and UnlockKeyed, with the cap of ADR 0064 §9 on a plain
//     max-chunk.
//
// What stays open after PR P3 of ADR 0063 §16:
//   - 9 to 11, and 18 to 22, which need a bucket, a key file or a command;
//   - 14, which needs a whole filesystem;
//   - of 8, the recorded requests;
//   - of 12, the logs at the debug level, since internal/seal logs nothing.
//
// Only review can show that Seal reads its plaintext once (property 15), and that
// key material is not passed by value to the package's other functions, where a
// traceback would print it (property 12; ADR 0062 §14, "What only review can
// show").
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
const g2Object = "7374726174612066696c6573797374656d20636f6e66696775726174696f6e0a666f726d617420330a656e6372797074696f6e206165732d3235362d67636d0a636f6d7072657373696f6e206e6f6e650a6d61782d6368756e6b20313034383537360a696420613061316132613361346135613661376138613961616162616361646165616662306231623262336234623562366237623862396261626262636264626562660a636865636b20363532346237376134376434353835613033626330633433386539653437323533623861623065636665633966306562353239663137633835636434616531300a"

const g2Len = 238

const g3Object = "7374726174612066696c6573797374656d20636f6e66696775726174696f6e0a666f726d617420330a656e6372797074696f6e206e6f6e650a636f6d7072657373696f6e206e6f6e650a6d61782d6368756e6b20313034383537360a696420613061316132613361346135613661376138613961616162616361646165616662306231623262336234623562366237623862396261626262636264626562660a636865636b20356638313930653539623235386236663038626464626530646133376265323132636334396430303439656364316363353761633737623639643638383230330a"

const g3Len = 231

const g3Check = "5f8190e59b258b6f08bddbe0da37be212cc49d0049ecd1cc57ac77b69d688203"

const g3SHA256 = "c115fa7c11a5df691520efed07846e204f6abeeac2e63d4b7c29017db2941c7e"

const g6P0Name = "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"

const g6P1Name = "82ba7e1f6f4171d3648bb4f785ca31992efe32df6e024acb5bccd297feb2f263"

const g6P2Name = "4b640d85ab3ba30fd02c9fc9db4a8928f416322ad27022ea58a65aaee68a4df2"

const g6P3Name = "631b84027d6b9e52b539c4e8373622d23032dfadc64d60af87339c9037e4f769"

const g8Object = "5346534900030100a0a1a2a3a4a5a6a7a8a9aaabacadaeafb0b1b2b3b4b5b6b7b8b9babbbcbdbebfc115fa7c11a5df691520efed07846e204f6abeeac2e63d4b7c29017db2941c7e000102030405060708090a0b0c0d0e0f101112131415161718191a1b1c1d1e1f202122232425262728292a2b2c2d2e2f303132333435363738393a3b3c3d3e3f404142434445464748494a4b4c4d4e4f505152535455565758595a5b5c5d5e5f606162636465666768696a6b6c6d6e6f707172737475767778797a7b7c7d7e7f808182838485868788898a8b8c8d8e8f909192939495969798999a9b9c9d9e9fa0a1a2a3a4a5a6a7a8a9aaabacadaeafb0b1b2b3b4b5b6b7b8b9babbbcbdbebfc0c1c2c3c4c5c6c7c8c9cacbcccdcecfd0d1d2d3d4d5d6d7d8d9dadbdcdddedfe0e1e2e3e4e5e6e7e8e9eaebecedeeeff0f1f2f3f4f5f6f7f8f9fa000102030405060708090a0b0c0d0e0f101112131415161718191a1b1c1d1e1f202122232425262728292a2b2c2d2e2f308728055147f911206fd7b8c50e3920e3fc5b51470c7f7f30938c357e8ee67108"

const g8Len = 404

// goldenLines are the golden vectors of ADR 0062 §14 that encrypted mode needs,
// line for line. G2.object is g2Object above. Each body begins with its block version, which
// is 1 for an encrypted block (ADR 0073 §3).
const goldenLines = `
G1.PRK 417e7502c38837c356dc6d3f1c84cfac0efea0e929628cb89ce52f74716620ad
G1.checkKey 36329cdba0a0eda3f52d3a032ed901d6ba26a2eb29b0891832dbb7716561ba26
G1.fsinfoKey f994ab980feca02fd00c657f0ba9042c9bedee6b43f9fb1f7a5c321caca60bca
G1.nameKey.data cb11f37abb4bdbdff4a5e0a22baf31c30e7f25ed0e15d9501263c2e9d635564e
G1.nameKey.indirect 2305cd21ed5545b7c38ddb2d826ed519247b41d03aee33c5a792dd670510f31b
G1.nameKey.inode-file 547f4f6fca40e6d950cc274aabacc40ec162c22c896ffa1dd39d79660b2072a2
G1.nameKey.dirent 12798b02bbed375ea214d70b089385cbc5e712d95a1c1dce6bab5189d37d4d99
G1.bodyKey dd6a13f21f3264c42a6a431e88c9bc4d2bf4bb0c48347d6a44499ed7916307ba
G2.check 6524b77a47d4585a03bc0c438e9e47253b8ab0ecfec9f0eb529f17c85cd4ae10
G2.sha256 f86551227f06b3434b7046f472e8b7208bbf603130370daf5f28df89b1151d5c
G2.len 238
G4.P0.data.name 855d1428821aa7f391b913e9aa2a702757eec9a796d2060857de0e9a13825e75
G4.P0.data.A 7374726174612f332f626c6f636b2f646174612f855d1428821aa7f391b913e9aa2a702757eec9a796d2060857de0e9a13825e75
G4.P0.data.blockKey 3642d6804bd18bdba55816744da9bf70b8eae6f24799ae587e37697343c0ef18
G4.P0.data.body 0104687e769001504480f2d4e733965caa
G4.P0.indirect.name 62ae79c317cdb081281ffe89007097cbeca0ecbff6e29da36bf8867a4ac32c6e
G4.P0.indirect.A 7374726174612f332f626c6f636b2f696e6469726563742f62ae79c317cdb081281ffe89007097cbeca0ecbff6e29da36bf8867a4ac32c6e
G4.P0.indirect.blockKey 136e30f9edf9b66e8eb0bd83d6f2980d629039d24af699b4a316460f29761e63
G4.P0.indirect.body 01cfc616b69dc759a536a08aed87051b03
G4.P0.inode-file.name 553e34861e0edc5263d173834e478ecff9e20227a180da9d622d4eb92c78efef
G4.P0.inode-file.A 7374726174612f332f626c6f636b2f696e6f64652d66696c652f553e34861e0edc5263d173834e478ecff9e20227a180da9d622d4eb92c78efef
G4.P0.inode-file.blockKey e9ad102f455fced40d3042e0eabdea3cb54f5772de032d58a634b29522f866c3
G4.P0.inode-file.body 01df9b5360e2d1fe0d3003a93d8525052e
G4.P0.dirent.name f07c165e05800f6ad1d30d35db602d7b662bbce8757d19ca7b8c05911d6c839d
G4.P0.dirent.A 7374726174612f332f626c6f636b2f646972656e742ff07c165e05800f6ad1d30d35db602d7b662bbce8757d19ca7b8c05911d6c839d
G4.P0.dirent.blockKey 4154abc011edfece00c2e66ac9bfbaecb35281334e64f9e3d5ec9944c7d0f4fb
G4.P0.dirent.body 01d4f817a4656feb57380dc932755cf057
G4.P1.data.name 793816da5bfd2537f747497b8c38a150624c0ae0ed7f20b04a2b600af4fc90dd
G4.P1.data.A 7374726174612f332f626c6f636b2f646174612f793816da5bfd2537f747497b8c38a150624c0ae0ed7f20b04a2b600af4fc90dd
G4.P1.data.blockKey b769d2596c60bb1a74aa5f42ca8c0d1cfa35be34bc9c9588001b4259a82d18fb
G4.P1.data.body 0183e2fa429aa4d01899b602fb2d5be8b91cc9ab6b7c7e
G4.P1.indirect.name db07249d2b12948e11992ed9750f48e9d9e79a8877ba4a18fdbd87134512e98e
G4.P1.indirect.A 7374726174612f332f626c6f636b2f696e6469726563742fdb07249d2b12948e11992ed9750f48e9d9e79a8877ba4a18fdbd87134512e98e
G4.P1.indirect.blockKey bd2e042d5974db5e5d51d06d695b133030d3a6261befb692254dc63ddd44a332
G4.P1.indirect.body 01e6444cc8972c64862975ded5eaa49b75aafd4f117a05
G4.P1.inode-file.name de2be2d1cf403f6a62fa4efc97df384445071915cb10e3f424a43c233f447191
G4.P1.inode-file.A 7374726174612f332f626c6f636b2f696e6f64652d66696c652fde2be2d1cf403f6a62fa4efc97df384445071915cb10e3f424a43c233f447191
G4.P1.inode-file.blockKey 408f8136ebbed005dcfee27c3558cc6554ccafa8e45538aa0e070a65f72dd957
G4.P1.inode-file.body 01ecc9e99d2cab2ef851f7b06c2e8d9a948470da380c18
G4.P1.dirent.name 302646e7de74ef90b3519f85191d9ab8f65ac1aaa5caf845c7afbfa7a20ae840
G4.P1.dirent.A 7374726174612f332f626c6f636b2f646972656e742f302646e7de74ef90b3519f85191d9ab8f65ac1aaa5caf845c7afbfa7a20ae840
G4.P1.dirent.blockKey f5f72a3ce311ff82fb935e3ef0db2d054f06b50db5f4e9b6284e66831d1c27e7
G4.P1.dirent.body 01f62a569893f65882c6cc19d3f6bbb771a16403fe0a94
G5.P2.indirect.name f34b875001bd9a9c98d9214005f702456f97763a9e30b36710b6b447377e8caa
G5.P2.indirect.blockKey a49f72e1bbd7868273c249308899923981a1ff2d46465ce3e6b8d0fa65427087
G5.P2.indirect.tag 96db43d71088d835bfa51e38d3ddee24
G5.P2.indirect.rest-sha256 daed474ab533b3fb092fa3a4008cb06bd764cc340b499b39cc9b44c59d9130db
G5.P3.data.name 17b6b7760ca914d223bb6700b92d6bc7aa387893de00225de9eeeb51f5317860
G5.P3.data.blockKey fb8df43178f532a64f23971f5b8b55d5ea85e8b01d0fc30882b1fd6b3d92e16f
G5.P3.data.tag 2fb7270d16f502f3a4711302e2bedf70
G5.P3.data.rest-sha256 29a90379633c80fa3429c44aaf8b9ace40c3e0ea78824c273703c8a07ef1c9e5
G7.msgKey 2fb595320dd602395b0a692d626bee7928cc917ad59ad5bffa1f4900203fc4c7
G7.AD 5346534900030200a0a1a2a3a4a5a6a7a8a9aaabacadaeafb0b1b2b3b4b5b6b7b8b9babbbcbdbebff86551227f06b3434b7046f472e8b7208bbf603130370daf5f28df89b1151d5cc0c1c2c3c4c5c6c7c8c9cacbcccdcecfd0d1d2d3d4d5d6d7d8d9dadbdcdddedf
G7.object 5346534900030200a0a1a2a3a4a5a6a7a8a9aaabacadaeafb0b1b2b3b4b5b6b7b8b9babbbcbdbebff86551227f06b3434b7046f472e8b7208bbf603130370daf5f28df89b1151d5cc0c1c2c3c4c5c6c7c8c9cacbcccdcecfd0d1d2d3d4d5d6d7d8d9dadbdcdddedf88449bb9868b87c51cb322b0b577a8657c7b5a716bfbd4501941e90d04c6f5e539548e900ffb2d25716a418a2ab1338be602c8815255d9186059cc00c88e6a762252a8fb84421f6d29c12c19beef5993203d407143cb5b304547619ea47b4ee91f1ed5140c039c524a505e6766b55804212a63271aa532a04d0f0e0e449cf29da828a6c8ffc0ae9c550e7b60efdd2d0f31ad02b4bf001cc7d71f8f3dad0955a9502f28748e3e2de1c9765393213587f16046fb5ef9b01ec54fd5e0bcc670a39c9c077cbcd74ad8335c76bb89c5328e71418b46c474f42ca8184b05984bcb9e031466fe17d0c7f4283156274fed4757b529e9a2747fb0ffa8f869fffee6d3b507d192cb6c2f58564dd4753152c486b1f512e71d633079f41d873f6d28a73be225de1ed2e5a302a46dcb768e0851d9fca0b063570d993eeb5ffa0ba9ef
G7.len 420
G9.PRK 8dcaa3c5075c39d7951948c3dfcd807f9a3b9738d263846e7443337f2e316d03
G9.name 0c6bd4fa97fecf76e4e7f13244401a3b1fd94adb0f09871ac7404733bdf7e6c5
G10.name 793816da5bfd2537f747497b8c38a150624c0ae0ed7f20b04a2b600af4fc90dd
G10.body 010c2b8b99e8af24c40cc976fcd23722d4
G10.tag-passes true
G10.name-matches false
`

// golden returns the value of one line of goldenLines.
func golden(t testing.TB, name string) string {
	t.Helper()
	for _, line := range strings.Split(goldenLines, "\n") {
		if value, ok := strings.CutPrefix(line, name+" "); ok {
			return value
		}
	}
	t.Fatalf("this test has no golden vector %q", name)
	return ""
}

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

// plainBody is the body of version 0 that ADR 0062 §3 gives a plaintext in plain mode.
func plainBody(p []byte) []byte { return append([]byte{0}, p...) }

// configLines returns the six lines before the check line, each with its LF. The
// compression is none; compression_test.go has the other word (ADR 0073 §6).
func configLines(format, encryption, maxChunk, id string) []string {
	return []string{
		lineOne,
		"format " + format + "\n",
		"encryption " + encryption + "\n",
		"compression none\n",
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
	mNoKey
	mKeySpent
	mKeyNotUsed
	mKeyMismatch
	mNewer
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
		"ErrNoKey", "ErrKeySpent", "policy.ErrKeyNotUsed", "policy.ErrKeyMismatch",
		"ErrNewer",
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
	for _, c := range []struct {
		target error
		bit    match
	}{
		{policy.ErrKeyMissing, mKeyMissing},
		{seal.ErrNoKey, mNoKey},
		{seal.ErrKeySpent, mKeySpent},
		{policy.ErrKeyNotUsed, mKeyNotUsed},
		{policy.ErrKeyMismatch, mKeyMismatch},
		{seal.ErrNewer, mNewer},
	} {
		if errors.Is(err, c.target) {
			m |= c.bit
		}
	}
	return m
}

// checkMatch reports an error that is nil, or that matches more or less than
// want. It also reports one that shows a key of G1 (ADR 0062 §13, invariant 8).
func checkMatch(t testing.TB, what string, err error, want match) {
	t.Helper()
	if err == nil {
		t.Errorf("%s: got no error, want one that matches %v (ADR 0062 §13)", what, want)
		return
	}
	if got := matchOf(err); got != want {
		t.Errorf("%s: %q matches %v, want %v (ADR 0062 §13)", what, err, got, want)
	}
	checkShowsNoKey(t, what+": the error", err.Error())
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
