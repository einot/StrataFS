// This test's own derivation of every value of ADR 0062 §2, §3, §5 and §6 except
// orderKey, with Go's standard library alone. strata gives nobody a derived key, and
// has no hook for a test that would (ADR 0062 §14). golden_test.go compares this
// derivation with the golden vectors, and the other tests compare strata with it.
package seal_test

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"slices"
	"strings"
	"testing"

	"strata/internal/seal"
)

const keyedText = "encrypted sealer"

// tagLen is the length of a GCM tag, and keyedFsinfoLeast the least length of an
// encrypted fsinfo (ADR 0062 §3, §5).
const tagLen = 16

const keyedFsinfoLeast = 120

// keyedExtra is what a body of version 1 has beside its ciphertext: the version byte and the
// tag (ADR 0062 §3, ADR 0073 §3).
const keyedExtra = 1 + tagLen

// kindWords are the words that the labels use (ADR 0062 §3).
var kindWords = map[seal.Kind]string{
	seal.KindData:      "data",
	seal.KindIndirect:  "indirect",
	seal.KindInodeFile: "inode-file",
	seal.KindDirent:    "dirent",
}

var zeroNonce = make([]byte, 12)

// primitive returns v. It panics on an error, which would be a fault of this test
// or of the standard library, so that a goroutine can use it too.
func primitive[T any](v T, err error) T {
	if err != nil {
		panic("a primitive that this test uses failed: " + err.Error())
	}
	return v
}

func hmacOf(key, data []byte) []byte {
	h := hmac.New(sha256.New, key)
	h.Write(data)
	return h.Sum(nil)
}

func gcmOf(key []byte) cipher.AEAD {
	return primitive(cipher.NewGCM(primitive(aes.NewCipher(key))))
}

func expand(key []byte, info string) []byte {
	return primitive(hkdf.Expand(sha256.New, key, info, 32))
}

// derived holds PRK and the keys of ADR 0062 §2 except orderKey, which are seven.
type derived struct {
	prk, check, fsinfo, body []byte
	names                    map[seal.Kind][]byte
}

func deriveKeys(key []byte, id [32]byte) derived {
	prk := primitive(hkdf.Extract(sha256.New, key, id[:]))
	d := derived{
		prk:    prk,
		check:  expand(prk, "strata/3/check"),
		fsinfo: expand(prk, "strata/3/fsinfo"),
		body:   expand(prk, "strata/3/body"),
		names:  map[seal.Kind][]byte{},
	}
	for k, word := range kindWords {
		d.names[k] = expand(prk, "strata/3/name/"+word)
	}
	return d
}

// goldenKey is K of the golden vectors, in a new slice each time.
func goldenKey() []byte {
	k := seqID(0)
	return k[:]
}

// otherKey is a key that has nothing to do with K.
func otherKey() []byte {
	k := seqID(0x81)
	return k[:]
}

func goldenKeys() derived { return deriveKeys(goldenKey(), goldenID()) }

func (d derived) nameOf(k seal.Kind, plaintext []byte) seal.Name {
	return seal.Name(hmacOf(d.names[k], plaintext))
}

// ad is A of ADR 0062 §3.
func (d derived) ad(k seal.Kind, name seal.Name) []byte {
	return append([]byte("strata/3/block/"+kindWords[k]+"/"), name[:]...)
}

func (d derived) blockKey(k seal.Kind, name seal.Name) []byte {
	return expand(d.body, string(d.ad(k, name)))
}

// sealAs seals plaintext under any name, which strata must never do. The body has block
// version 1, so the byte 1 stands in front of the ciphertext (ADR 0073 §3).
func (d derived) sealAs(k seal.Kind, name seal.Name, plaintext []byte) []byte {
	return gcmOf(d.blockKey(k, name)).Seal([]byte{1}, zeroNonce, plaintext, d.ad(k, name))
}

// openAs checks only the tag, and neither the block version nor the name.
func (d derived) openAs(k seal.Kind, name seal.Name, body []byte) ([]byte, error) {
	return gcmOf(d.blockKey(k, name)).Open(nil, zeroNonce, body[1:], d.ad(k, name))
}

func (d derived) bodyOf(k seal.Kind, plaintext []byte) []byte {
	return d.sealAs(k, d.nameOf(k, plaintext), plaintext)
}

func (d derived) msgKey(r []byte) []byte {
	return expand(d.fsinfo, "strata/3/fsinfo/"+string(r))
}

// sealFsinfo seals payload behind any header of 72 bytes, with a right tag.
func (d derived) sealFsinfo(header, r, payload []byte) []byte {
	ad := slices.Concat(header, r)
	return append(bytes.Clone(ad), gcmOf(d.msgKey(r)).Seal(nil, zeroNonce, payload, ad)...)
}

// keyedHeader is the header that belongs to an encrypted configuration object.
func keyedHeader(config []byte, id [32]byte) []byte {
	sum := sha256.Sum256(config)
	return slices.Concat([]byte("SFSI\x00\x03\x02\x00"), id[:], sum[:])
}

// keyedObject is an encrypted configuration object with a right check.
func keyedObject(key []byte, maxChunk string, id [32]byte) []byte {
	c := strings.Join(configLines("3", wordAES, maxChunk, idHex(id)), "")
	check := hmacOf(deriveKeys(key, id).check, []byte(c))
	return encryptedObject(maxChunk, id, hex.EncodeToString(check))
}

func newKey(t testing.TB, b []byte) *seal.Key {
	t.Helper()
	key, err := seal.NewKey(b)
	if err != nil {
		t.Fatalf("NewKey of %d bytes: %v, want a Key (ADR 0062 §13)", len(b), err)
	}
	if key == nil {
		t.Fatal("NewKey gave no error and a nil *Key, want a Key (ADR 0062 §13)")
	}
	return key
}

func mustUnlockKeyed(t testing.TB, object []byte, key *seal.Key) seal.Sealer {
	t.Helper()
	s, err := seal.UnlockKeyed(object, key)
	if err != nil {
		t.Fatalf("UnlockKeyed of a valid object with its key: %v, want a sealer (ADR 0062 §10)", err)
	}
	if s == nil {
		t.Fatal("UnlockKeyed gave no error and a nil Sealer, want a sealer (ADR 0062 §13)")
	}
	return s
}

// keyedSealer is a sealer under K.
func keyedSealer(t testing.TB, maxChunk string, id [32]byte) seal.Sealer {
	t.Helper()
	return mustUnlockKeyed(t, keyedObject(goldenKey(), maxChunk, id), newKey(t, goldenKey()))
}

func g2Sealer(t testing.TB) seal.Sealer {
	t.Helper()
	return mustUnlockKeyed(t, unhex(t, g2Object), newKey(t, goldenKey()))
}
