package dir

import (
	"encoding/binary"
	"strings"

	"strata/internal/vfs"
)

// The header, which leaves and nodes share, and the byte format of an entry (ADR
// 0066 §2). Offsets in an entry are from its first byte.
const (
	leafMagic    = "SDIR"
	blockVersion = 1

	versionAt  = 4
	levelAt    = 5
	countAt    = 6
	reservedAt = 8
	headerSize = 16

	numberAt = 8
	typeAt   = 16
	lengthAt = 17
	nameAt   = entryHeader
)

// readHeader judges the first six rules of ADR 0066 §9 in their order, and
// returns the count. The block has at least headerSize+least and at most
// headerSize+most bytes. fits says whether a count goes with the length.
func readHeader(p []byte, magic string, level, least, most int, fits func(count int) bool) (int, error) {
	if len(p) < headerSize+least || len(p) > headerSize+most {
		return 0, malformed(RuleLength)
	}
	if string(p[:versionAt]) != magic {
		return 0, malformed(RuleMagic)
	}
	if v := p[versionAt]; v != blockVersion {
		return 0, &MalformedError{Rule: RuleVersion, Version: v}
	}
	if int(p[levelAt]) != level {
		return 0, malformed(RuleLevel)
	}
	count := int(binary.BigEndian.Uint16(p[countAt:]))
	if count == 0 || !fits(count) {
		return 0, malformed(RuleCount)
	}
	if binary.BigEndian.Uint64(p[reservedAt:]) != 0 {
		return 0, malformed(RuleReserved)
	}
	return count, nil
}

// newBlock returns the header of a block, with room for size bytes after it.
func newBlock(magic string, level, count, size int) []byte {
	b := make([]byte, 0, headerSize+size)
	b = append(b, magic...)
	b = append(b, blockVersion, byte(level))
	b = binary.BigEndian.AppendUint16(b, uint16(count))
	return binary.BigEndian.AppendUint64(b, 0)
}

// DecodeLeaf judges the plaintext of a leaf by ADR 0066 §9, and reports the first
// rule that is broken. The error is a *MalformedError with a zero Ref, or
// ErrInvalid for an Expect that no block can meet. The result shares no memory
// with plaintext, but its names share one copy of the text: one name that is kept
// keeps all of it.
func DecodeLeaf(plaintext []byte, want Expect) ([]Entry, error) {
	return decodeLeaf(plaintext, want, realLimits())
}

// decodeLeaf is DecodeLeaf with other limits (ADR 0066 §12).
func decodeLeaf(p []byte, want Expect, l limits) ([]Entry, error) {
	if want.Level != 0 || !want.possible(l) {
		return nil, ErrInvalid
	}
	count, err := readHeader(p, leafMagic, 0, minEntry, l.leaf, func(count int) bool {
		return count*minEntry <= len(p)-headerSize
	})
	if err != nil {
		return nil, err
	}
	raw := p[headerSize:]
	entries, err := readEntries(raw, count, want.Range)
	if err != nil {
		return nil, err
	}
	if uint64(len(raw)) != want.Sum.Bytes || uint64(count) != uint64(want.Sum.Count) {
		return nil, malformed(RuleChild)
	}
	return entries, nil
}

// LeafCount is the number of entries that the header of a leaf claims, and at most the number that
// its length allows. It is 0 for a block that is too short for a header. It judges nothing else.
func LeafCount(plaintext []byte) int {
	if len(plaintext) < headerSize {
		return 0
	}
	count := int(binary.BigEndian.Uint16(plaintext[countAt:]))
	return min(count, (len(plaintext)-headerSize)/minEntry)
}

// readEntries reads count packed entries, which must fill raw, and judges them by
// the rules from RuleEntry to RuleEnd (ADR 0066 §9). r is the range of their
// block. The caller has compared count with the length of raw, at minEntry bytes
// for each. So an entry of 40 bytes in memory and the one copy of raw stay under
// 8 times the input.
func readEntries(raw []byte, count int, r Range) ([]Entry, error) {
	text := string(raw)
	entries := make([]Entry, 0, count)
	at, group := 0, 0
	for range count {
		left := len(raw) - at
		if left < minEntry {
			return nil, malformed(RuleEntry)
		}
		length := int(raw[at+lengthAt])
		if length == 0 || length > left-entryHeader {
			return nil, malformed(RuleEntry)
		}
		end := at + entryHeader + length
		e := Entry{
			Cookie: binary.BigEndian.Uint64(raw[at:]),
			Number: binary.BigEndian.Uint64(raw[at+numberAt:]),
			Type:   vfs.FileType(raw[at+typeAt]),
			Name:   text[at+nameAt : end],
		}
		var rule Rule
		if group, rule = judgeEntry(entries, group, e, r); rule != 0 {
			return nil, malformed(rule)
		}
		entries = append(entries, e)
		at = end
	}
	if at != len(raw) {
		return nil, malformed(RuleEnd)
	}
	return entries, nil
}

// judgeEntry judges e by the rules from RuleCookie to RuleDuplicate (ADR 0066
// §9), and returns the first that it breaks, or 0. before is the entries before
// it in the block, already judged. group is the index of the first of them that
// has the hash of the last. The result is the same index with e at the end.
//
// The decoders and encodeLeaf share it, so that an encoder cannot make what its
// decoder refuses.
func judgeEntry(before []Entry, group int, e Entry, r Range) (int, Rule) {
	n := len(before)
	if e.Cookie < minCookie || e.Cookie > LastCookie {
		return 0, RuleCookie
	}
	if n > 0 && e.Cookie <= before[n-1].Cookie {
		return 0, RuleOrder
	}
	if !r.Contains(e.Cookie) {
		return 0, RuleRange
	}
	if e.Number < minNumber || e.Number > MaxNumber {
		return 0, RuleNumber
	}
	switch e.Type {
	case vfs.TypeReg, vfs.TypeDir, vfs.TypeLnk:
	default:
		return 0, RuleType
	}
	if e.Name == "." || e.Name == ".." ||
		strings.IndexByte(e.Name, '/') >= 0 || strings.IndexByte(e.Name, 0) >= 0 {
		return 0, RuleName
	}
	if n == 0 || hashOf(before[group].Cookie) != hashOf(e.Cookie) {
		return n, 0
	}
	// The cookies ascend, so at most 128 entries have one hash. That bounds this
	// loop for hostile input too.
	for i := group; i < n; i++ {
		if before[i].Name == e.Name {
			return 0, RuleDuplicate
		}
	}
	return group, 0
}

// EncodeLeaf returns the plaintext of a leaf, in a new slice. r is the range of
// the block. It returns ErrInvalid for what DecodeLeaf would refuse.
func EncodeLeaf(r Range, entries []Entry) ([]byte, error) {
	return encodeLeaf(r, entries, realLimits())
}

// encodeLeaf is EncodeLeaf with other limits (ADR 0066 §12).
func encodeLeaf(r Range, entries []Entry, l limits) ([]byte, error) {
	if !r.sound() || len(entries) == 0 {
		return nil, ErrInvalid
	}
	size, group := 0, 0
	for i, e := range entries {
		// The field has one byte, so a longer name would be cut in silence.
		if len(e.Name) == 0 || len(e.Name) > maxName {
			return nil, ErrInvalid
		}
		var rule Rule
		if group, rule = judgeEntry(entries[:i], group, e, r); rule != 0 {
			return nil, ErrInvalid
		}
		size += e.Size()
		if size > l.leaf {
			return nil, ErrInvalid
		}
	}

	b := newBlock(leafMagic, 0, len(entries), size)
	for _, e := range entries {
		b = binary.BigEndian.AppendUint64(b, e.Cookie)
		b = binary.BigEndian.AppendUint64(b, e.Number)
		b = append(b, byte(e.Type), byte(len(e.Name)))
		b = append(b, e.Name...)
	}
	return b, nil
}
