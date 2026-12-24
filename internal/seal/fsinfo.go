package seal

import (
	"bytes"
	"encoding/binary"
	"fmt"
)

// FsinfoObjectKey is the key of fsinfo, and MaxFsinfoObject its largest length in
// bytes (ADR 0067 §4). OpenFsinfo refuses a longer object with ErrCorrupt, before
// it looks at any byte. SealFsinfo refuses a payload that would give one, as a
// fault of the caller.
const (
	FsinfoObjectKey = "fsinfo"
	MaxFsinfoObject = 65536
)

// The header of fsinfo, which both modes share (ADR 0062 §5). Integers are
// big-endian:
//
//	offset size field
//	0      4    magic       ASCII "SFSI"
//	4      2    format      3
//	6      1    encryption  1 = none, 2 = AES-256-GCM
//	7      1    reserved    zero
//	8      32   id          the configuration object's id
//	40     32   config      SHA-256 of the whole configuration object
//
// What follows it is the mode's own.
const (
	fsinfoMagic     = "SFSI"
	fsinfoHeaderLen = 72

	fsinfoEncryptionNone  byte = 1
	fsinfoEncryptionKeyed byte = 2
)

// An encrypted fsinfo has 32 random bytes after the header, and then the
// ciphertext and its tag. keyedFsinfoStart is where the ciphertext begins, and
// keyedFsinfoLeast is the length with an empty payload, 120 (ADR 0062 §5).
const (
	keyedFsinfoStart = fsinfoHeaderLen + 32
	keyedFsinfoLeast = keyedFsinfoStart + gcmTagLen
)

// fsinfoHeader is what a header says beyond its constants. A sealer has one, and
// opens only an fsinfo that says the same.
type fsinfoHeader struct {
	encryption byte
	id         [32]byte
	config     [32]byte
}

// appendTo appends the encoded header to b.
func (h fsinfoHeader) appendTo(b []byte) []byte {
	b = append(b, fsinfoMagic...)
	b = binary.BigEndian.AppendUint16(b, formatVersion)
	b = append(b, h.encryption, 0)
	b = append(b, h.id[:]...)
	return append(b, h.config[:]...)
}

// checkFsinfoPayload refuses a payload whose object would be longer than
// MaxFsinfoObject, as a fault of the caller. least is the length of the mode's
// object with an empty payload. It is taken from the limit and not added to
// length, so no length can overflow.
func checkFsinfoPayload(length, least int) error {
	if limit := MaxFsinfoObject - least; length > limit {
		return fmt.Errorf("seal: an fsinfo payload of %d bytes is above the limit of %d", length, limit)
	}
	return nil
}

// check makes the checks of ADR 0062 §5 that come before the tag or the digest,
// in its order: the first that fails decides the error. least is the shortest
// object of the mode, and is never below fsinfoHeaderLen.
//
// Both limits on the length come before the format, so an object outside them is
// damaged, whatever format it names (ADR 0062 §5; ADR 0067 §4).
func (h fsinfoHeader) check(object []byte, least int) error {
	if len(object) > MaxFsinfoObject {
		return fmt.Errorf("fsinfo is too long: %w", ErrCorrupt)
	}
	if len(object) < least {
		return fmt.Errorf("fsinfo is too short: %w", ErrCorrupt)
	}
	if string(object[:4]) != fsinfoMagic {
		return fmt.Errorf("fsinfo does not begin as one: %w", ErrCorrupt)
	}
	if format := binary.BigEndian.Uint16(object[4:6]); format != formatVersion {
		return &UnknownFormatError{Format: uint64(format)}
	}
	if object[7] != 0 {
		return fmt.Errorf("the reserved byte of fsinfo is not zero: %w", ErrCorrupt)
	}
	if object[6] != h.encryption || !bytes.Equal(object[8:40], h.id[:]) || !bytes.Equal(object[40:72], h.config[:]) {
		return fmt.Errorf("%w: %w", ErrCorrupt, ErrOtherConfig)
	}
	return nil
}
