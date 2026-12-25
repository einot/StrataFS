package seal

import (
	"bytes"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"strconv"

	"strata/internal/policy"
)

// ConfigObjectKey is the key of the configuration object in the bucket, and
// MaxConfigObject is its largest length in bytes (ADR 0062 §6).
const (
	ConfigObjectKey = "strata-config"
	MaxConfigObject = 1024
)

// The words of the configuration object. Every later format keeps the first line
// and the label of the format line, so that each release can name a newer one.
const (
	configFirstLine = "strata filesystem configuration\n"

	labelFormat      = "format "
	labelEncryption  = "encryption "
	labelCompression = "compression "
	labelMaxChunk    = "max-chunk "
	labelID          = "id "
	labelCheck       = "check "

	wordPlain     = "none"
	wordEncrypted = "aes-256-gcm"
)

// The range of max-chunk and its step, in bytes. The range of a plain filesystem
// ends at maxPlainMaxChunk, and that of an encrypted one at maxMaxChunk. They are
// uint64 because the largest does not fit an int on a 32-bit platform.
const (
	minMaxChunk      uint64 = 4096
	maxMaxChunk      uint64 = 4294966272
	maxPlainMaxChunk uint64 = 16777216
	maxChunkStep     uint64 = 1024
)

// Config is what a verified configuration object says. It holds no secret (ADR
// 0062 §13).
type Config struct {
	Encrypted   bool
	Compression Compression
	MaxChunk    uint32
	ID          [32]byte
}

// FilesystemID is what clients see as the id of the filesystem (ADR 0067 §7).
func (c Config) FilesystemID() uint64 {
	sum := sha256.Sum256(append([]byte(labelFilesystemID), c.ID[:]...))
	// 0 becomes 1, so that 0 is never the id of a filesystem.
	return max(binary.BigEndian.Uint64(sum[:8]), 1)
}

// UnverifiedConfig is what a configuration object says when nobody has verified
// the check of an encrypted one. Nothing that opens a block accepts it (ADR 0062
// §13).
type UnverifiedConfig struct {
	Encrypted   bool
	Compression Compression
	MaxChunk    uint32
	ID          [32]byte
}

// NewPlainConfig draws an id, and returns the bytes of a new configuration
// object for a filesystem that is not encrypted. It refuses a maxChunk that a
// reader of the object would refuse, and then a c that is not valid (ADR 0062 §6,
// §13; ADR 0073 §14).
func NewPlainConfig(maxChunk uint32, c Compression) ([]byte, error) {
	if err := checkMaxChunk(false, uint64(maxChunk)); err != nil {
		return nil, err
	}
	if err := checkCompression(c); err != nil {
		return nil, err
	}
	config := Config{Compression: c, MaxChunk: maxChunk}
	if _, err := rand.Read(config.ID[:]); err != nil {
		return nil, errors.New("seal: no random bytes for the id of the filesystem")
	}
	covered := encodeCovered(config)
	return appendCheck(covered, sha256.Sum256(covered)), nil
}

// NewKeyedConfig draws an id, and returns the bytes of a new configuration object
// for a filesystem that is encrypted under key. It returns ErrNoKey if there is
// no key and ErrKeySpent for a spent one. After that it refuses a maxChunk that a
// reader of the object would refuse, and then a c that is not valid (ADR 0062 §6,
// §13; ADR 0073 §14).
func NewKeyedConfig(maxChunk uint32, c Compression, key *Key) ([]byte, error) {
	held, err := key.lockLive()
	if err != nil {
		return nil, err
	}
	defer held.mu.RUnlock()

	if err := checkMaxChunk(true, uint64(maxChunk)); err != nil {
		return nil, err
	}
	if err := checkCompression(c); err != nil {
		return nil, err
	}
	if err := checkGCM(); err != nil {
		return nil, err
	}
	config := Config{Encrypted: true, Compression: c, MaxChunk: maxChunk}
	if _, err := rand.Read(config.ID[:]); err != nil {
		return nil, errors.New("seal: no random bytes for the id of the filesystem")
	}
	prk, err := extract(held.k[:], config.ID[:])
	if err != nil {
		return nil, err
	}
	covered := encodeCovered(config)
	check, err := keyedCheck(prk, covered)
	if err != nil {
		return nil, err
	}
	return appendCheck(covered, check), nil
}

// ReadUnverifiedConfig decodes a configuration object without a key, and does
// not verify the check of an encrypted one. It verifies the check of a plain
// one, and returns ErrConfigDamaged if it does not match (ADR 0062 §6, §13).
func ReadUnverifiedConfig(object []byte) (UnverifiedConfig, error) {
	d, err := decodeConfig(object)
	if err != nil {
		return UnverifiedConfig{}, err
	}
	return UnverifiedConfig(d.config), nil
}

// UnlockPlain decodes a configuration object, verifies its check, asks
// policy.OpenFilesystem, and returns the sealer of that filesystem. It has no
// key to verify an encrypted object's check with, so there it goes on to the
// policy, which refuses (ADR 0062 §10, §13).
func UnlockPlain(object []byte) (Sealer, error) {
	d, err := decodeConfig(object)
	if err != nil {
		return nil, err
	}
	c := d.config
	p := policy.ProtectionNone
	if c.Encrypted {
		p = policy.ProtectionKeyed
	}
	// No key was given, so none was tried either.
	if err := policy.OpenFilesystem(p, false, false); err != nil {
		return nil, err
	}
	if c.Encrypted {
		// The policy never allows this. Were it ever to, a plain sealer would
		// write plaintext into an encrypted filesystem.
		return nil, errors.New("seal: an encrypted filesystem has no plain sealer")
	}
	return &plainSealer{config: c, digest: sha256.Sum256(object)}, nil
}

// UnlockKeyed decodes a configuration object, verifies its check under key, asks
// policy.OpenFilesystem, and returns the sealer of that filesystem. The sealer
// does not need key after that, so the caller can destroy it. It returns ErrNoKey
// if there is no key and ErrKeySpent for a spent one, before it looks at the
// object (ADR 0062 §6, §10, §13).
func UnlockKeyed(object []byte, key *Key) (Sealer, error) {
	held, err := key.lockLive()
	if err != nil {
		return nil, err
	}
	defer held.mu.RUnlock()

	d, err := decodeConfig(object)
	if err != nil {
		return nil, err
	}
	// The key has nothing to verify in a plain object, so there it goes on to the
	// policy, which refuses.
	p := policy.ProtectionNone
	var prk []byte
	verified := false
	if d.config.Encrypted {
		p = policy.ProtectionKeyed
		if prk, err = extract(held.k[:], d.config.ID[:]); err != nil {
			return nil, err
		}
		check, err := keyedCheck(prk, d.covered)
		if err != nil {
			return nil, err
		}
		verified = hmac.Equal(check[:], d.check[:])
	}
	if err := policy.OpenFilesystem(p, true, verified); err != nil {
		return nil, err
	}
	if !d.config.Encrypted {
		// The policy never allows this. Were it ever to, the operator who gave a
		// key would get a filesystem that the key does not protect.
		return nil, errors.New("seal: a filesystem that is not encrypted has no encrypted sealer")
	}
	if err := checkGCM(); err != nil {
		return nil, err
	}
	keys, err := newSealerKeys(prk)
	if err != nil {
		return nil, err
	}
	return &keyedSealer{
		config: d.config,
		digest: sha256.Sum256(object),
		keys:   func() *sealerKeys { return keys },
	}, nil
}

// checkMaxChunk judges a max-chunk: a multiple of 1024 from 4096 to 4294966272 in
// an encrypted object, and to 16777216, which is 16 MiB, in a plain one. It is the
// one place that does, for the decoder and for the code that makes an object, so
// strata never writes an object that a mount would call damaged.
//
// Only a plain object has the lower cap (ADR 0062 §6): no key protects it, so
// whoever can write the bucket can raise its max-chunk, and with it what one fetch
// reads. The value is a choice (ADR 0064 §9): a read of 1 MiB touches at most 2
// chunks, and at 16 MiB the whole mount can fetch 8 chunks at once.
func checkMaxChunk(encrypted bool, maxChunk uint64) error {
	upper := maxPlainMaxChunk
	if encrypted {
		upper = maxMaxChunk
	}
	if maxChunk < minMaxChunk || maxChunk > upper || maxChunk%maxChunkStep != 0 {
		return fmt.Errorf("seal: max-chunk %d is not a multiple of %d from %d to %d", maxChunk, maxChunkStep, minMaxChunk, upper)
	}
	return nil
}

// damagedConfig is the error for a configuration object whose part is wrong. The
// part is a constant text, and never bytes of the object.
func damagedConfig(part string) error {
	return fmt.Errorf("%w: %s", ErrConfigDamaged, part)
}

// decodedConfig is what decodeConfig finds in an object. covered is every byte
// before the check line, in memory of its own.
type decodedConfig struct {
	config  Config
	check   [32]byte
	covered []byte
}

// decodeConfig decodes a configuration object in the order of ADR 0062 §6, and
// verifies the check of a plain one. The check of an encrypted one is left to
// the caller, since it needs the key.
//
// The format is judged before anything after it is looked at, because a later
// format may have other lines there. The rest is parsed only as far as finding
// the values needs: encoding them again and comparing is what refuses every
// other spelling, so one configuration has one encoding.
func decodeConfig(object []byte) (decodedConfig, error) {
	if len(object) > MaxConfigObject {
		return decodedConfig{}, damagedConfig("it is too long")
	}
	rest, ok := bytes.CutPrefix(object, []byte(configFirstLine))
	if !ok {
		return decodedConfig{}, damagedConfig("the first line")
	}
	value, rest, ok := cutLine(rest, labelFormat)
	if !ok {
		return decodedConfig{}, damagedConfig("the format line")
	}
	format, ok := parseDecimal(value)
	if !ok {
		return decodedConfig{}, damagedConfig("the format line")
	}
	if format != formatVersion {
		return decodedConfig{}, &UnknownFormatError{Format: format}
	}

	var c Config
	value, rest, ok = cutLine(rest, labelEncryption)
	if !ok {
		return decodedConfig{}, damagedConfig("the encryption line")
	}
	switch string(value) {
	case wordPlain:
	case wordEncrypted:
		c.Encrypted = true
	default:
		return decodedConfig{}, damagedConfig("the encryption line")
	}

	// A word that this release does not know is damage too, and not a newer release
	// (ADR 0073 §7).
	value, rest, ok = cutLine(rest, labelCompression)
	if !ok {
		return decodedConfig{}, damagedConfig("the compression line")
	}
	if c.Compression, ok = parseCompression(value); !ok {
		return decodedConfig{}, damagedConfig("the compression line")
	}

	value, rest, ok = cutLine(rest, labelMaxChunk)
	if !ok {
		return decodedConfig{}, damagedConfig("the max-chunk line")
	}
	maxChunk, ok := parseDecimal(value)
	if !ok || checkMaxChunk(c.Encrypted, maxChunk) != nil {
		return decodedConfig{}, damagedConfig("the max-chunk line")
	}
	c.MaxChunk = uint32(maxChunk) // checkMaxChunk's range fits

	value, rest, ok = cutLine(rest, labelID)
	if !ok {
		return decodedConfig{}, damagedConfig("the id line")
	}
	if c.ID, ok = parseHex32(value); !ok {
		return decodedConfig{}, damagedConfig("the id line")
	}

	value, _, ok = cutLine(rest, labelCheck)
	if !ok {
		return decodedConfig{}, damagedConfig("the check line")
	}
	check, ok := parseHex32(value)
	if !ok {
		return decodedConfig{}, damagedConfig("the check line")
	}

	covered := encodeCovered(c)
	sum := sha256.Sum256(covered)
	if !bytes.Equal(appendCheck(covered, check), object) {
		return decodedConfig{}, damagedConfig("it is not in its one valid form")
	}
	if !c.Encrypted && !hmac.Equal(sum[:], check[:]) {
		return decodedConfig{}, damagedConfig("the check does not match")
	}
	// appendCheck wrote only past the end of covered, so covered is still whole.
	return decodedConfig{config: c, check: check, covered: covered}, nil
}

// encodeCovered encodes the lines that the check covers: all but its own.
func encodeCovered(c Config) []byte {
	word := wordPlain
	if c.Encrypted {
		word = wordEncrypted
	}
	b := make([]byte, 0, 256)
	b = append(b, configFirstLine...)
	b = append(b, labelFormat...)
	b = strconv.AppendUint(b, formatVersion, 10)
	b = append(b, '\n')
	b = append(b, labelEncryption...)
	b = append(b, word...)
	b = append(b, '\n')
	b = append(b, labelCompression...)
	b = append(b, c.Compression.String()...)
	b = append(b, '\n')
	b = append(b, labelMaxChunk...)
	b = strconv.AppendUint(b, uint64(c.MaxChunk), 10)
	b = append(b, '\n')
	b = append(b, labelID...)
	b = hex.AppendEncode(b, c.ID[:])
	return append(b, '\n')
}

// appendCheck completes an object from the lines that its check covers.
func appendCheck(covered []byte, check [32]byte) []byte {
	b := append(covered, labelCheck...)
	b = hex.AppendEncode(b, check[:])
	return append(b, '\n')
}

// cutLine takes one line off b, and returns what follows label on it.
func cutLine(b []byte, label string) (value, rest []byte, ok bool) {
	b, ok = bytes.CutPrefix(b, []byte(label))
	if !ok {
		return nil, nil, false
	}
	value, rest, ok = bytes.Cut(b, []byte{'\n'})
	if !ok {
		return nil, nil, false
	}
	return value, rest, true
}

// parseDecimal reads 1 to 10 decimal digits with no leading zero. It is written
// out because an error of strconv quotes its input, and strconv takes a sign.
// Ten digits cannot overflow a uint64.
func parseDecimal(b []byte) (uint64, bool) {
	if len(b) < 1 || len(b) > 10 || (b[0] == '0' && len(b) > 1) {
		return 0, false
	}
	var n uint64
	for _, d := range b {
		if d < '0' || d > '9' {
			return 0, false
		}
		n = n*10 + uint64(d-'0')
	}
	return n, true
}

// parseHex32 reads 32 bytes of hex. It takes upper case, which decodeConfig
// refuses when it encodes the values again. The error of hex is dropped, since
// it quotes the input.
func parseHex32(b []byte) (out [32]byte, ok bool) {
	if len(b) != hex.EncodedLen(len(out)) {
		return [32]byte{}, false
	}
	if _, err := hex.Decode(out[:], b); err != nil {
		return [32]byte{}, false
	}
	return out, true
}
