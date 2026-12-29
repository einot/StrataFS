package seal

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"log/slog"
)

// keyedText is all that an encrypted sealer prints.
const keyedText = "encrypted sealer"

// gcmTagLen is the length in bytes of the tag that ends every encrypted body and
// fsinfo (ADR 0062 §3, §5).
const gcmTagLen = 16

// The labels of ADR 0062 §2, §3 and §5, and of ADR 0067 §7. The 3 in each is the
// bucket format, so a later format never derives a key of this one. The last three
// are completed by a kind, by a kind and a name, and by the random bytes of one
// fsinfo.
const (
	labelCheckKey  = "strata/3/check"
	labelFsinfoKey = "strata/3/fsinfo"
	labelBodyKey   = "strata/3/body"
	labelOrderKey  = "strata/3/dir-order"

	// This one derives no key. It goes before the id in the hash of
	// Config.FilesystemID, which is public, and a plain filesystem uses it too.
	labelFilesystemID = "strata/3/fsid"

	labelNameKey = "strata/3/name/"
	labelBlock   = "strata/3/block/"
	labelMessage = "strata/3/fsinfo/"
)

// sealerKeys is all the key material that an encrypted sealer keeps. Each key has
// one use (ADR 0062 §2). It never changes once it is made.
type sealerKeys struct {
	names  [KindDirent + 1][]byte // by Kind; the zero Kind has none
	body   []byte
	fsinfo []byte
	order  []byte
}

// keyedSealer is the Sealer of an encrypted filesystem. A name is a keyed hash of
// the plaintext, and a body is encrypted under a key that is derived from the
// name. So one key only ever encrypts one plaintext, which is what makes its zero
// nonce safe (ADR 0062 §3, §4).
//
// It never changes after UnlockKeyed makes it, which is what makes it safe for
// concurrent use. It keeps no hash or cipher object: each call makes its own.
//
// Its key material is behind a function and not a pointer, for the reason that
// Key gives: fmt can print through a pointer in an unexported field, and never
// looks behind a function. The other fields are public.
type keyedSealer struct {
	config Config
	digest [32]byte // SHA-256 of the whole configuration object
	keys   func() *sealerKeys
}

var (
	_ Sealer         = (*keyedSealer)(nil)
	_ fmt.Formatter  = keyedSealer{}
	_ slog.LogValuer = keyedSealer{}
)

// Format writes the fixed text for every verb and flag (ADR 0062 §8, §13).
func (s keyedSealer) Format(f fmt.State, _ rune) {
	io.WriteString(f, keyedText)
}

// LogValue is the fixed text (ADR 0062 §8, §13).
func (s keyedSealer) LogValue() slog.Value {
	return slog.StringValue(keyedText)
}

// Config returns what the configuration object says (ADR 0062 §13).
func (s *keyedSealer) Config() Config {
	return s.config
}

// MaxBody is the limit of a plaintext, the block version and the tag (ADR 0073 §3).
func (s *keyedSealer) MaxBody(k Kind) int64 {
	if !k.Valid() {
		return 0
	}
	return maxPlaintext(k, s.config) + versionLen + gcmTagLen
}

// Name hashes the plaintext under the name key of its kind, so one plaintext has
// another name as each kind (ADR 0062 §3).
func (s *keyedSealer) Name(k Kind, plaintext []byte) (Name, error) {
	if err := checkPlaintext(k, int64(len(plaintext)), maxPlaintext(k, s.config)); err != nil {
		return Name{}, err
	}
	return s.name(k, plaintext)
}

// Seal reads plaintext once, to copy it, and then names and encrypts the copy.
// If it encrypted bytes other than those it named, one key and nonce could
// encrypt two plaintexts, and GCM would fail for both (ADR 0062 §4, case 5; §13).
//
// The block version is always versionEncrypted. It stands before the ciphertext, and
// is not in the associated data (ADR 0073 §3, §4, §18).
func (s *keyedSealer) Seal(k Kind, plaintext []byte, want Name) ([]byte, error) {
	if err := checkPlaintext(k, int64(len(plaintext)), maxPlaintext(k, s.config)); err != nil {
		return nil, err
	}
	if want == (Name{}) {
		return nil, errors.New("seal: asked to seal a block under the name of a hole")
	}
	buf := make([]byte, versionLen+len(plaintext), versionLen+len(plaintext)+gcmTagLen)
	buf[0] = versionEncrypted
	own := buf[versionLen:]
	copy(own, plaintext)
	name, err := s.name(k, own)
	if err != nil {
		return nil, err
	}
	if name != want {
		return nil, fmt.Errorf("sealing a block of kind %s: %w", k, ErrNameMismatch)
	}
	gcm, a, err := s.blockCipher(k, name)
	if err != nil {
		return nil, err
	}
	return gcm.Seal(buf[:versionLen], zeroNonce(gcm), own, a), nil
}

// Open returns the plaintext of body once it has passed every check of ADR 0062 §3
// and ADR 0073 §5, in new memory.
func (s *keyedSealer) Open(k Kind, name Name, body []byte) ([]byte, error) {
	if err := checkKind(k); err != nil {
		return nil, err
	}
	if name == (Name{}) {
		return nil, errors.New("seal: asked to open a block under the name of a hole")
	}
	if int64(len(body)) > s.MaxBody(k) {
		return nil, fmt.Errorf("a block of kind %s is too long: %w", k, ErrCorrupt)
	}
	return openBody(k, versionEncrypted, body, func(rest []byte) ([]byte, error) {
		return s.openRest(k, name, rest)
	})
}

// openRest opens rest, which is what follows the version byte of an encrypted block:
// the ciphertext and the tag.
//
// The name is computed again although the tag has passed. The tag shows only that
// someone with the key made the body, and GCM does not promise that a body opens
// under one key alone.
func (s *keyedSealer) openRest(k Kind, name Name, rest []byte) ([]byte, error) {
	if len(rest) < gcmTagLen {
		return nil, fmt.Errorf("a block of kind %s is too short: %w", k, ErrCorrupt)
	}
	// A failure here is of this process and not of the body, so it is not damage.
	gcm, a, err := s.blockCipher(k, name)
	if err != nil {
		return nil, err
	}
	plaintext, err := gcm.Open(nil, zeroNonce(gcm), rest, a)
	if err != nil {
		return nil, fmt.Errorf("the tag of a block of kind %s does not match: %w", k, ErrCorrupt)
	}
	if Name(mac(s.keys().names[k], plaintext)) != name {
		return nil, fmt.Errorf("a block of kind %s does not have its name: %w", k, ErrCorrupt)
	}
	return plaintext, nil
}

// SealFsinfo puts the header and 32 new random bytes before payload, and encrypts
// payload under a key that those bytes give. They are new for every call, a retry
// included, because fsinfo has no name that could give each payload its own key
// (ADR 0062 §5).
func (s *keyedSealer) SealFsinfo(payload []byte) ([]byte, error) {
	if err := checkFsinfoPayload(len(payload), keyedFsinfoLeast); err != nil {
		return nil, err
	}
	object := make([]byte, 0, keyedFsinfoLeast+len(payload))
	object = s.fsinfoHeader().appendTo(object)
	object = object[:keyedFsinfoStart]
	if _, err := rand.Read(object[fsinfoHeaderLen:]); err != nil {
		return nil, errors.New("seal: no random bytes for the key of fsinfo")
	}
	object = append(object, payload...)
	ad := object[:keyedFsinfoStart]
	gcm, err := s.fsinfoCipher(ad[fsinfoHeaderLen:])
	if err != nil {
		return nil, err
	}
	return gcm.Seal(ad, zeroNonce(gcm), object[keyedFsinfoStart:], ad), nil
}

// OpenFsinfo returns the payload in new memory, once the header is this
// filesystem's and the tag matches (ADR 0062 §5).
func (s *keyedSealer) OpenFsinfo(object []byte) ([]byte, error) {
	if err := s.fsinfoHeader().check(object, keyedFsinfoLeast); err != nil {
		return nil, err
	}
	ad := object[:keyedFsinfoStart]
	gcm, err := s.fsinfoCipher(ad[fsinfoHeaderLen:])
	if err != nil {
		return nil, err
	}
	payload, err := gcm.Open(nil, zeroNonce(gcm), object[keyedFsinfoStart:], ad)
	if err != nil {
		return nil, fmt.Errorf("the tag of fsinfo does not match: %w", ErrCorrupt)
	}
	return payload, nil
}

// DirHash hashes the name under the order key, so only a holder of the key file
// can compute the order of a directory (ADR 0066 §1).
func (s *keyedSealer) DirHash(name string) uint64 {
	return dirHash(mac(s.keys().order, []byte(name)))
}

// fsinfoHeader is the header of every fsinfo of this filesystem.
func (s *keyedSealer) fsinfoHeader() fsinfoHeader {
	return fsinfoHeader{encryption: fsinfoEncryptionKeyed, id: s.config.ID, config: s.digest}
}

// name is the name of b as kind k, which the caller has checked. It refuses 32
// zero bytes, which stand for a hole, although no input that gives them is known
// (ADR 0062 §3).
func (s *keyedSealer) name(k Kind, b []byte) (Name, error) {
	name := Name(mac(s.keys().names[k], b))
	if name == (Name{}) {
		return Name{}, errors.New("seal: the plaintext has the name of a hole")
	}
	return name, nil
}

// blockCipher returns the cipher of the one block that has this kind and name,
// and its associated data. The same bytes are the info of its key (ADR 0062 §3).
func (s *keyedSealer) blockCipher(k Kind, name Name) (gcm cipher.AEAD, a []byte, err error) {
	a = []byte(labelBlock + k.String() + "/")
	a = append(a, name[:]...)
	key, err := expand(s.keys().body, string(a))
	if err != nil {
		return nil, nil, err
	}
	gcm, err = newGCM(key)
	if err != nil {
		return nil, nil, err
	}
	return gcm, a, nil
}

// fsinfoCipher returns the cipher of the one fsinfo that holds the random bytes r
// (ADR 0062 §5).
func (s *keyedSealer) fsinfoCipher(r []byte) (cipher.AEAD, error) {
	key, err := expand(s.keys().fsinfo, labelMessage+string(r))
	if err != nil {
		return nil, err
	}
	return newGCM(key)
}

// The functions below take and return key material only as a slice, or behind the
// pointer of a cipher. The traceback of a panic prints the first bytes of an array
// argument, but only the address, length and capacity of a slice (ADR 0062 §8).

// newSealerKeys derives the keys that a sealer keeps. It keeps no reference to
// prk (ADR 0062 §2).
func newSealerKeys(prk []byte) (*sealerKeys, error) {
	keys := new(sealerKeys)
	var err error
	for k := KindData; k.Valid(); k++ {
		if keys.names[k], err = expand(prk, labelNameKey+k.String()); err != nil {
			return nil, err
		}
	}
	if keys.body, err = expand(prk, labelBodyKey); err != nil {
		return nil, err
	}
	if keys.fsinfo, err = expand(prk, labelFsinfoKey); err != nil {
		return nil, err
	}
	if keys.order, err = expand(prk, labelOrderKey); err != nil {
		return nil, err
	}
	return keys, nil
}

// extract makes the PRK of a filesystem from the key file's bytes and the
// filesystem's id. The id is the salt, so two filesystems with one key file share
// no key (ADR 0062 §2).
func extract(k, id []byte) ([]byte, error) {
	prk, err := hkdf.Extract(sha256.New, k, id)
	if err != nil {
		return nil, fmt.Errorf("seal: cannot derive a key: %w", err)
	}
	return prk, nil
}

// expand derives one key from another (ADR 0062 §2).
func expand(key []byte, info string) ([]byte, error) {
	out, err := hkdf.Expand(sha256.New, key, info, keyLen)
	if err != nil {
		return nil, fmt.Errorf("seal: cannot derive a key: %w", err)
	}
	return out, nil
}

// keyedCheck is the check of an encrypted configuration object, over the lines
// that it covers. It is public (ADR 0062 §6).
func keyedCheck(prk, covered []byte) ([32]byte, error) {
	checkKey, err := expand(prk, labelCheckKey)
	if err != nil {
		return [32]byte{}, err
	}
	return mac(checkKey, covered), nil
}

// mac is the HMAC-SHA-256 of b. It makes a hash for each call, since one is not
// safe for concurrent use. Its result is never a secret key: it is the name of a
// block, a check, the digest of a name in a directory, or the order key of a plain
// filesystem, which is public (ADR 0066 §1).
func mac(key, b []byte) [32]byte {
	h := hmac.New(sha256.New, key)
	h.Write(b)
	return [32]byte(h.Sum(nil))
}

// newGCM returns AES-256-GCM under key.
func newGCM(key []byte) (cipher.AEAD, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, fmt.Errorf("seal: cannot use AES-256: %w", err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("seal: cannot use AES-256-GCM: %w", err)
	}
	return gcm, nil
}

// checkGCM reports whether Go lets this process use AES-256-GCM with a nonce that
// strata gives, which it does not under GODEBUG=fips140=only. Asking first keeps
// strata from writing a configuration object that it cannot use. The key is zero
// bytes, and nothing is encrypted under it.
func checkGCM() error {
	_, err := newGCM(make([]byte, keyLen))
	return err
}

// zeroNonce is the one nonce of format 3. It is safe only because no key encrypts
// two messages (ADR 0062 §4, §5).
func zeroNonce(gcm cipher.AEAD) []byte {
	return make([]byte, gcm.NonceSize())
}
