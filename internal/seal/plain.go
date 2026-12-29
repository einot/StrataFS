package seal

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"sync"
)

// plainText is all that a plain sealer prints.
const plainText = "plain sealer"

// plainFsinfoLeast is the length of a plain fsinfo with an empty payload: the
// header and the digest (ADR 0062 §5).
const plainFsinfoLeast = fsinfoHeaderLen + sha256.Size

// plainSealer is the Sealer of a filesystem that is not encrypted. A body is the
// block version and the plaintext, and a name is the SHA-256 of the plaintext alone.
// That finds accidental damage, and claims nothing against anyone who can write the
// bucket (ADR 0062 §1, §3; ADR 0073 §3).
//
// Its config and digest never change after UnlockPlain makes it, and orderOnce
// guards the rest, which is what makes it safe for concurrent use.
type plainSealer struct {
	config Config
	digest [32]byte // SHA-256 of the whole configuration object

	// order is the order key, which the first DirHash derives. Only orderKey
	// touches the two. It is public, so it is not behind a function (ADR 0066 §1).
	orderOnce sync.Once
	order     [32]byte
}

var (
	_ Sealer         = (*plainSealer)(nil)
	_ fmt.Formatter  = (*plainSealer)(nil)
	_ slog.LogValuer = (*plainSealer)(nil)
)

// Format writes the fixed text for every verb and flag (ADR 0062 §13).
func (s *plainSealer) Format(f fmt.State, _ rune) {
	io.WriteString(f, plainText)
}

// LogValue is the fixed text (ADR 0062 §13).
func (s *plainSealer) LogValue() slog.Value {
	return slog.StringValue(plainText)
}

// Config returns what the configuration object says (ADR 0062 §13).
func (s *plainSealer) Config() Config {
	return s.config
}

// MaxBody is the limit of a plaintext and the block version (ADR 0073 §3).
func (s *plainSealer) MaxBody(k Kind) int64 {
	if !k.Valid() {
		return 0
	}
	return maxPlaintext(k, s.config) + versionLen
}

// Name hashes the plaintext alone: in plain mode the kind does not enter (ADR
// 0062 §3).
func (s *plainSealer) Name(k Kind, plaintext []byte) (Name, error) {
	if err := checkPlaintext(k, int64(len(plaintext)), maxPlaintext(k, s.config)); err != nil {
		return Name{}, err
	}
	return plainName(plaintext)
}

// Seal reads plaintext once, to copy it. It names the copy, so a caller that
// changes its buffer meanwhile gets a refusal or a body that has its name, and
// never a body stored under another name (ADR 0062 §13). The block version is always
// versionRegular (ADR 0073 §3, §18).
func (s *plainSealer) Seal(k Kind, plaintext []byte, want Name) ([]byte, error) {
	if err := checkPlaintext(k, int64(len(plaintext)), maxPlaintext(k, s.config)); err != nil {
		return nil, err
	}
	if want == (Name{}) {
		return nil, errors.New("seal: asked to seal a block under the name of a hole")
	}
	body := make([]byte, versionLen+len(plaintext))
	body[0] = versionRegular
	copy(body[versionLen:], plaintext)
	name, err := plainName(body[versionLen:])
	if err != nil {
		return nil, err
	}
	if name != want {
		return nil, fmt.Errorf("sealing a block of kind %s: %w", k, ErrNameMismatch)
	}
	return body, nil
}

// Open returns the plaintext of body once it has passed every check of ADR 0062 §3
// and ADR 0073 §5, in new memory.
//
// The length is judged here even though a fetch bounds it with
// store.WithMaxBytes: a body can also come from a cache tier, which has no such
// reader (ADR 0063 §4).
func (s *plainSealer) Open(k Kind, name Name, body []byte) ([]byte, error) {
	if err := checkKind(k); err != nil {
		return nil, err
	}
	if name == (Name{}) {
		return nil, errors.New("seal: asked to open a block under the name of a hole")
	}
	if int64(len(body)) > s.MaxBody(k) {
		return nil, fmt.Errorf("a block of kind %s is too long: %w", k, ErrCorrupt)
	}
	return openBody(k, versionRegular, body, func(rest []byte) ([]byte, error) {
		return s.openRest(k, name, rest)
	})
}

// openRest opens rest, which is what follows the version byte of a regular block. It
// hashes its own copy, so the bytes that were checked are the bytes that it returns,
// even if whoever gave the body still writes to it. The capacity of the copy is its
// length, so that the cache of the block layer keeps it without another copy (ADR
// 0063 §6; ADR 0073 §10).
func (s *plainSealer) openRest(k Kind, name Name, rest []byte) ([]byte, error) {
	plaintext := make([]byte, len(rest))
	copy(plaintext, rest)
	if Name(sha256.Sum256(plaintext)) != name {
		return nil, fmt.Errorf("a block of kind %s does not have its name: %w", k, ErrCorrupt)
	}
	return plaintext, nil
}

// SealFsinfo puts the header before payload and a digest of both after it. The
// digest is of the copy, so the object is whole even if payload changes
// meanwhile. It draws nothing (ADR 0062 §5, §13).
func (s *plainSealer) SealFsinfo(payload []byte) ([]byte, error) {
	if err := checkFsinfoPayload(len(payload), plainFsinfoLeast); err != nil {
		return nil, err
	}
	object := make([]byte, 0, plainFsinfoLeast+len(payload))
	object = s.fsinfoHeader().appendTo(object)
	object = append(object, payload...)
	digest := sha256.Sum256(object)
	return append(object, digest[:]...), nil
}

// OpenFsinfo returns a copy of the payload. A slice of object would have spare
// capacity over the digest, and an append would write there (ADR 0062 §5, §13).
func (s *plainSealer) OpenFsinfo(object []byte) ([]byte, error) {
	if err := s.fsinfoHeader().check(object, plainFsinfoLeast); err != nil {
		return nil, err
	}
	end := len(object) - sha256.Size
	digest := sha256.Sum256(object[:end])
	if !bytes.Equal(digest[:], object[end:]) {
		return nil, fmt.Errorf("the digest of fsinfo does not match: %w", ErrCorrupt)
	}
	return bytes.Clone(object[fsinfoHeaderLen:end]), nil
}

// DirHash hashes the name under a key that everybody who can read the
// configuration object can compute, so here the order hides nothing (ADR 0066 §1).
func (s *plainSealer) DirHash(name string) uint64 {
	return dirHash(mac(s.orderKey(), []byte(name)))
}

// orderKey is the key of DirHash, made from the public id once for each sealer
// (ADR 0066 §1). Nobody may change what it returns.
func (s *plainSealer) orderKey() []byte {
	s.orderOnce.Do(func() {
		s.order = mac(s.config.ID[:], []byte(labelOrderKey))
	})
	return s.order[:]
}

// fsinfoHeader is the header of every fsinfo of this filesystem.
func (s *plainSealer) fsinfoHeader() fsinfoHeader {
	return fsinfoHeader{encryption: fsinfoEncryptionNone, id: s.config.ID, config: s.digest}
}

// plainName is the plain name of b. It refuses 32 zero bytes, which stand for a
// hole, although no input that gives them is known (ADR 0062 §3).
func plainName(b []byte) (Name, error) {
	name := Name(sha256.Sum256(b))
	if name == (Name{}) {
		return Name{}, errors.New("seal: the plaintext has the name of a hole")
	}
	return name, nil
}
