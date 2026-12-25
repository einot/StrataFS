package dir

// Spec: ADR 0066 §9 (the rules of a leaf and of a node, their order, and the
// test of RuleGrid), §2 (the blocks), §3 (the shape), §11 (the errors) and §12
// (test 3). ADR 0067 §3 and §13 (test 34) for RuleVersion.
//
// The blocks are made by a raw builder of this file, and not by the encoders.

import (
	"bytes"
	"encoding/binary"
	"errors"
	"strings"
	"testing"

	"strata/internal/block"
	"strata/internal/seal"
	"strata/internal/vfs"
)

const (
	rulesHash    uint64 = 0x01020304050607
	rulesHalf    uint64 = 1 << 55
	rulesQuarter uint64 = 1 << 54
	rulesEighth  uint64 = 1 << 53
	rulesEnd     uint64 = 1 << 56
)

// rulesSmall are limits with which a small node reaches every step of RuleGrid.
func rulesSmall() limits {
	return limits{leaf: 100, node: 4, group: 2}
}

// rulesCookie is the cookie of §1.
func rulesCookie(hash, c uint64) uint64 {
	return hash<<7 | c
}

func rulesE(cookie, number uint64, typ vfs.FileType, name string) Entry {
	return Entry{Cookie: cookie, Number: number, Type: typ, Name: name}
}

// rulesOne is a leaf with one entry.
func rulesOne(cookie, number uint64, typ vfs.FileType, name string) []byte {
	return rulesLeaf(rulesE(cookie, number, typ, name))
}

// rulesLeaf writes a leaf by the tables of §2, and judges nothing.
func rulesLeaf(entries ...Entry) []byte {
	p := []byte{'S', 'D', 'I', 'R', 1, 0}
	p = binary.BigEndian.AppendUint16(p, uint16(len(entries)))
	p = append(p, make([]byte, 8)...)
	for _, e := range entries {
		p = binary.BigEndian.AppendUint64(p, e.Cookie)
		p = binary.BigEndian.AppendUint64(p, e.Number)
		p = append(p, byte(e.Type), byte(len(e.Name)))
		p = append(p, e.Name...)
	}
	return p
}

// rulesC is a child whose name is 32 times id.
func rulesC(id byte, start uint64, bits uint8, nodes int, size uint64, count uint32) Child {
	var name seal.Name
	for i := range name {
		name[i] = id
	}
	return Child{
		Name:  name,
		Range: Range{Start: start, Bits: bits},
		Sum:   Sum{Nodes: nodes, Bytes: size, Count: count},
	}
}

// rulesNode writes a node by the tables of §2, and judges nothing.
func rulesNode(level byte, children ...Child) []byte {
	p := []byte{'S', 'D', 'I', 'X', 1, level}
	p = binary.BigEndian.AppendUint16(p, uint16(len(children)))
	p = append(p, make([]byte, 8)...)
	for _, c := range children {
		var start, size [8]byte
		binary.BigEndian.PutUint64(start[:], c.Range.Start)
		binary.BigEndian.PutUint64(size[:], c.Sum.Bytes)
		p = append(p, c.Name[:]...)
		p = append(p, start[1:]...)
		p = append(p, c.Range.Bits)
		p = binary.BigEndian.AppendUint16(p, uint16(c.Sum.Nodes))
		p = append(p, size[2:]...)
		p = binary.BigEndian.AppendUint32(p, c.Sum.Count)
	}
	return p
}

// rulesPatch is a copy of p with b at offset.
func rulesPatch(p []byte, offset int, b ...byte) []byte {
	q := bytes.Clone(p)
	copy(q[offset:], b)
	return q
}

// rulesMore is a copy of p with b after it.
func rulesMore(p []byte, b ...byte) []byte {
	return append(bytes.Clone(p), b...)
}

// rulesPair are the two entries of the vector L1, in 41 bytes.
func rulesPair() []Entry {
	return []Entry{
		rulesE(rulesCookie(rulesHash, 0), 700, 1, "a"),
		rulesE(rulesCookie(rulesHash, 1), 3, 5, "link"),
	}
}

// rulesFull are 240 of the longest entries, which have 65,520 bytes together.
func rulesFull() []Entry {
	entries := make([]Entry, 240)
	for i := range entries {
		n := uint64(i)
		entries[i] = rulesE(rulesCookie(n+1, 0), n+2, 1, strings.Repeat("x", 255))
	}
	return entries
}

// rulesFullNode are n children side by side, each of 40,000 bytes. So no two of
// them fit in one leaf.
func rulesFullNode(n int) []Child {
	children := make([]Child, n)
	for i := range children {
		children[i] = rulesC(0x20, uint64(i)<<45, 45, 0, 40000, 1000)
	}
	return children
}

// rulesMany are two sound children of level 1 with 2^32 + 400,000,000 entries
// together, which no count of 4 bytes can state.
func rulesMany() []Child {
	return []Child{
		rulesC(0x20, 0, 55, 700, 50000000000, 2347483648),
		rulesC(0x40, rulesHalf, 55, 700, 50000000000, 2347483648),
	}
}

// rulesLeafExpect is what a truthful parent says of the leaf p. If no parent can
// say that, it is a sum that a parent can say, so that the block is judged and not
// the Expect.
func rulesLeafExpect(r Range, p []byte, l limits) Expect {
	sum := Sum{Bytes: 41, Count: 2}
	if len(p) >= 16 {
		size := uint64(len(p) - 16)
		count := uint64(binary.BigEndian.Uint16(p[6:]))
		if count > 0 && size >= 19*count && size <= 273*count && size <= uint64(l.leaf) {
			sum = Sum{Bytes: size, Count: uint32(count)}
		}
	}
	return Expect{Level: 0, Range: r, Sum: sum}
}

// rulesNodeExpect is the same for the node p.
func rulesNodeExpect(level int, r Range, top bool, p []byte, l limits) Expect {
	var nodes int
	var size, count uint64
	for at := 16; at+52 <= len(p); at += 52 {
		var wide [8]byte
		copy(wide[2:], p[at+42:at+48])
		nodes++
		size += binary.BigEndian.Uint64(wide[:])
		count += uint64(binary.BigEndian.Uint32(p[at+48:]))
	}
	sum := Sum{Nodes: 2, Bytes: 200, Count: 4}
	possible := count > 0 && size >= 19*count && size <= 273*count
	if possible && nodes <= l.node && uint64(nodes) <= count {
		sum = Sum{Nodes: nodes, Bytes: size, Count: uint32(count)}
	}
	return Expect{Level: level, Range: r, Top: top, Sum: sum}
}

// rulesRefused holds the form of the error of a decoder (§11, and ADR 0067 §3 for
// RuleVersion).
func rulesRefused(t *testing.T, err error, rule Rule) {
	t.Helper()
	var m *MalformedError
	if !errors.As(err, &m) {
		t.Fatalf("ADR 0066 §9: the error is %v, want a *MalformedError with %v", err, rule)
	}
	if m.Rule != rule {
		t.Errorf("ADR 0066 §9: the rule is %v, want %v", m.Rule, rule)
	}
	if m.Ref != (block.Ref{}) {
		t.Errorf("ADR 0066 §11: the Ref is %v, want the zero Ref", m.Ref)
	}
	if wrong := fakeSort(err, m.Version); wrong != "" {
		t.Errorf("ADR 0067 §12: the error is %v, but %s", err, wrong)
	}
	if errors.Is(err, ErrInvalid) {
		t.Errorf("ADR 0066 §11: %v matches ErrInvalid, but the block is at fault", err)
	}
}

// rulesRefusedBlock is rulesRefused for the block p. For RuleVersion, the error must have
// the version that p says.
func rulesRefusedBlock(t *testing.T, err error, rule Rule, p []byte) {
	t.Helper()
	rulesRefused(t, err, rule)
	if wrong := fakeSort(err, fakeVersion(p)); wrong != "" {
		t.Errorf("ADR 0067 §12: the error is %v, but %s", err, wrong)
	}
}

// rulesInvalid holds that err is ErrInvalid, and not an error for damage.
func rulesInvalid(t *testing.T, err error) {
	t.Helper()
	if !errors.Is(err, ErrInvalid) {
		t.Errorf("ADR 0066 §11: the error is %v, want ErrInvalid", err)
	}
	if errors.Is(err, ErrMalformed) {
		t.Errorf("ADR 0066 §11: %v matches ErrMalformed, want only ErrInvalid", err)
	}
}

// rulesLeafCase is a leaf that is accepted if rule is 0, and else refused by it.
// The zero limits are the real ones, the zero Range is Ω, and the zero Sum is what
// rulesLeafExpect gives.
type rulesLeafCase struct {
	name  string
	l     limits
	r     Range
	block []byte
	said  Sum
	rule  Rule
}

func rulesRunLeaf(t *testing.T, cases []rulesLeafCase) {
	t.Helper()
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			l, r := c.l, c.r
			if l == (limits{}) {
				l = realLimits()
			}
			if r == (Range{}) {
				r = Whole()
			}
			want := rulesLeafExpect(r, c.block, l)
			if c.said != (Sum{}) {
				want.Sum = c.said
			}
			got, err := decodeLeaf(c.block, want, l)
			if c.rule != 0 {
				rulesRefusedBlock(t, err, c.rule, c.block)
				return
			}
			if err != nil {
				t.Fatalf("ADR 0066 §9: a sound leaf is refused: %v", err)
			}
			if !bytes.Equal(rulesLeaf(got...), c.block) {
				t.Errorf("ADR 0066 §2: the entries are not those of the block: %+v", got)
			}
		})
	}
}

// rulesNodeCase is the same for a node. The zero level is 1.
type rulesNodeCase struct {
	name  string
	l     limits
	level int
	r     Range
	top   bool
	block []byte
	said  Sum
	rule  Rule
}

func rulesRunNode(t *testing.T, cases []rulesNodeCase) {
	t.Helper()
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			l, r, level := c.l, c.r, c.level
			if l == (limits{}) {
				l = realLimits()
			}
			if r == (Range{}) {
				r = Whole()
			}
			if level == 0 {
				level = 1
			}
			want := rulesNodeExpect(level, r, c.top, c.block, l)
			if c.said != (Sum{}) {
				want.Sum = c.said
			}
			got, err := decodeNode(c.block, want, l)
			if c.rule != 0 {
				rulesRefusedBlock(t, err, c.rule, c.block)
				return
			}
			if err != nil {
				t.Fatalf("ADR 0066 §9: a sound node is refused: %v", err)
			}
			if !bytes.Equal(rulesNode(byte(level), got...), c.block) {
				t.Errorf("ADR 0066 §2: the children are not those of the block: %+v", got)
			}
		})
	}
}

// TestRuleLeafHeader covers the six rules that are judged before the entries.
func TestRuleLeafHeader(t *testing.T) {
	sound := rulesLeaf(rulesPair()...)
	shortest := rulesOne(128, 2, 1, "a")
	longest := rulesLeaf(rulesFull()...)
	small := limits{leaf: 64, node: 4, group: 2}
	first := rulesE(128, 2, 1, "abcdefghijklmn")
	small64 := rulesLeaf(first, rulesE(256, 3, 1, "abcdefghijklmn"))
	small65 := rulesLeaf(first, rulesE(256, 3, 1, "abcdefghijklmno"))

	cases := []rulesLeafCase{
		{name: "sound", block: sound},

		{name: "length 0", block: nil, rule: RuleLength},
		{name: "length 16", block: sound[:16], rule: RuleLength},
		{name: "length 34", block: shortest[:34], rule: RuleLength},
		{name: "length 35", block: shortest},
		{name: "length 65536", block: longest},
		{name: "length 65537", block: rulesMore(longest, 0), rule: RuleLength},
		{name: "small limit, 64 bytes of entries", l: small, block: small64},
		{name: "small limit, 65 bytes of entries", l: small, block: small65, rule: RuleLength},

		{name: "magic of a node", block: rulesPatch(sound, 0, 'S', 'D', 'I', 'X'), rule: RuleMagic},
		{name: "magic with a wrong first byte", block: rulesPatch(sound, 0, 's'), rule: RuleMagic},
		{name: "magic zero", block: rulesPatch(sound, 0, 0, 0, 0, 0), rule: RuleMagic},

		{name: "version 0", block: rulesPatch(sound, 4, 0), rule: RuleVersion},
		{name: "version 2", block: rulesPatch(sound, 4, 2), rule: RuleVersion},
		{name: "version 255", block: rulesPatch(sound, 4, 255), rule: RuleVersion},

		{name: "level 1", block: rulesPatch(sound, 5, 1), rule: RuleLevel},
		{name: "level 255", block: rulesPatch(sound, 5, 255), rule: RuleLevel},

		{name: "count 0", block: rulesPatch(sound, 6, 0, 0), rule: RuleCount},
		{name: "count 3 in 41 bytes", block: rulesPatch(sound, 6, 0, 3), rule: RuleCount},
		{name: "count 65535", block: rulesPatch(sound, 6, 0xff, 0xff), rule: RuleCount},
		{name: "count 2 in 38 bytes", block: rulesLeaf(rulesE(128, 2, 1, "a"), rulesE(256, 3, 1, "b"))},
		{name: "count 2 in 37 bytes", block: rulesLeaf(rulesE(128, 2, 1, "a"), rulesE(256, 3, 1, "b"))[:53], rule: RuleCount},

		{name: "reserved byte 0", block: rulesPatch(sound, 8, 1), rule: RuleReserved},
		{name: "reserved byte 1", block: rulesPatch(sound, 9, 1), rule: RuleReserved},
		{name: "reserved byte 2", block: rulesPatch(sound, 10, 1), rule: RuleReserved},
		{name: "reserved byte 3", block: rulesPatch(sound, 11, 1), rule: RuleReserved},
		{name: "reserved byte 4", block: rulesPatch(sound, 12, 1), rule: RuleReserved},
		{name: "reserved byte 5", block: rulesPatch(sound, 13, 1), rule: RuleReserved},
		{name: "reserved byte 6", block: rulesPatch(sound, 14, 1), rule: RuleReserved},
		{name: "reserved byte 7", block: rulesPatch(sound, 15, 0x80), rule: RuleReserved},
	}
	rulesRunLeaf(t, cases)
}

// TestRuleLeafEntry covers the rules of one entry, from RuleEntry to
// RuleDuplicate.
func TestRuleLeafEntry(t *testing.T) {
	long := rulesE(128, 2, 1, strings.Repeat("x", 30))
	after := rulesE(256, 3, 1, "second")
	two := rulesLeaf(long, after)
	narrow := Range{Start: 1 << 20, Bits: 4}
	low := narrow.Start
	high := low + 15
	h0, h1, h2 := rulesCookie(rulesHash, 0), rulesCookie(rulesHash, 1), rulesCookie(rulesHash, 2)
	next := rulesCookie(rulesHash+1, 0)

	cases := []rulesLeafCase{
		{name: "sound", block: two},

		{name: "a last name of 0 bytes", block: rulesLeaf(long, rulesE(256, 3, 1, "")), rule: RuleEntry},
		{name: "a first name of 0 bytes", block: rulesLeaf(rulesE(128, 2, 1, ""), rulesE(256, 3, 1, "second")), rule: RuleEntry},
		{name: "cut in the cookie", block: two[:len(two)-20], rule: RuleEntry},
		{name: "cut in the number", block: two[:len(two)-14], rule: RuleEntry},
		{name: "cut before the length", block: two[:len(two)-7], rule: RuleEntry},
		{name: "cut after the header", block: two[:len(two)-6], rule: RuleEntry},
		{name: "cut in the name", block: two[:len(two)-1], rule: RuleEntry},
		{name: "nothing of the last entry", block: two[:len(two)-24], rule: RuleEntry},

		{name: "cookie 0", block: rulesOne(0, 2, 1, "a"), rule: RuleCookie},
		{name: "cookie 127", block: rulesOne(127, 2, 1, "a"), rule: RuleCookie},
		{name: "cookie 128", block: rulesOne(128, 2, 1, "a")},
		{name: "cookie 2^63 - 1", block: rulesOne(1<<63-1, 2, 1, "a")},
		{name: "cookie 2^63", block: rulesOne(1<<63, 2, 1, "a"), rule: RuleCookie},
		{name: "cookie 2^64 - 1", block: rulesOne(1<<64-1, 2, 1, "a"), rule: RuleCookie},

		{name: "an equal cookie", block: rulesLeaf(rulesE(h1, 2, 1, "a"), rulesE(h1, 3, 1, "b")), rule: RuleOrder},
		{name: "a cookie one lower", block: rulesLeaf(rulesE(h1, 2, 1, "a"), rulesE(h0, 3, 1, "b")), rule: RuleOrder},
		{name: "a cookie one higher", block: rulesLeaf(rulesE(h1, 2, 1, "a"), rulesE(h2, 3, 1, "b"))},

		{name: "the hash before the range", r: narrow, block: rulesOne(rulesCookie(low-1, 127), 2, 1, "a"), rule: RuleRange},
		{name: "the first hash of the range", r: narrow, block: rulesOne(rulesCookie(low, 0), 2, 1, "a")},
		{name: "the last hash of the range", r: narrow, block: rulesOne(rulesCookie(high, 127), 2, 1, "a")},
		{name: "the hash after the range", r: narrow, block: rulesOne(rulesCookie(high+1, 0), 2, 1, "a"), rule: RuleRange},
		{name: "the hash after a range of one", r: Range{Start: low, Bits: 0}, block: rulesOne(rulesCookie(low+1, 0), 2, 1, "a"), rule: RuleRange},
		{name: "the hash of a range of one", r: Range{Start: low, Bits: 0}, block: rulesOne(rulesCookie(low, 5), 2, 1, "a")},

		{name: "number 0", block: rulesOne(h0, 0, 1, "a"), rule: RuleNumber},
		{name: "number 1", block: rulesOne(h0, 1, 1, "a"), rule: RuleNumber},
		{name: "number 2", block: rulesOne(h0, 2, 1, "a")},
		{name: "number 2^39 - 1", block: rulesOne(h0, 1<<39-1, 1, "a")},
		{name: "number 2^39", block: rulesOne(h0, 1<<39, 1, "a"), rule: RuleNumber},
		{name: "number 2^64 - 1", block: rulesOne(h0, 1<<64-1, 1, "a"), rule: RuleNumber},

		{name: "type 0", block: rulesOne(h0, 2, 0, "a"), rule: RuleType},
		{name: "type 1", block: rulesOne(h0, 2, 1, "a")},
		{name: "type 2", block: rulesOne(h0, 2, 2, "a")},
		{name: "type 3", block: rulesOne(h0, 2, 3, "a"), rule: RuleType},
		{name: "type 4", block: rulesOne(h0, 2, 4, "a"), rule: RuleType},
		{name: "type 5", block: rulesOne(h0, 2, 5, "a")},
		{name: "type 6", block: rulesOne(h0, 2, 6, "a"), rule: RuleType},
		{name: "type 7", block: rulesOne(h0, 2, 7, "a"), rule: RuleType},
		{name: "type 255", block: rulesOne(h0, 2, 255, "a"), rule: RuleType},

		{name: "the name dot", block: rulesOne(h0, 2, 1, "."), rule: RuleName},
		{name: "the name dot dot", block: rulesOne(h0, 2, 1, ".."), rule: RuleName},
		{name: "the name dot dot dot", block: rulesOne(h0, 2, 1, "...")},
		{name: "a name that begins with a dot", block: rulesOne(h0, 2, 1, ".a")},
		{name: "the name slash", block: rulesOne(h0, 2, 1, "/"), rule: RuleName},
		{name: "a slash at the end", block: rulesOne(h0, 2, 1, "ab/"), rule: RuleName},
		{name: "the name NUL", block: rulesOne(h0, 2, 1, "\x00"), rule: RuleName},
		{name: "a NUL inside", block: rulesOne(h0, 2, 1, "a\x00b"), rule: RuleName},
		{name: "a name of 255 bytes", block: rulesOne(h0, 2, 1, strings.Repeat("x", 255))},
		{name: "a name that is not UTF-8", block: rulesOne(h0, 2, 1, "\xff\xfe")},

		{name: "two equal names with one hash", block: rulesLeaf(rulesE(h0, 2, 1, "a"), rulesE(h1, 3, 1, "a")), rule: RuleDuplicate},
		{name: "equal names with another between", block: rulesLeaf(rulesE(h0, 2, 1, "a"), rulesE(h1, 3, 1, "b"), rulesE(h2, 4, 1, "a")), rule: RuleDuplicate},
		{name: "equal names in the second group", block: rulesLeaf(rulesE(128, 2, 1, "z"), rulesE(h0, 3, 1, "a"), rulesE(h1, 4, 1, "a")), rule: RuleDuplicate},
		{name: "equal names with c 0 and 5", block: rulesLeaf(rulesE(h0, 2, 1, "a"), rulesE(rulesCookie(rulesHash, 5), 3, 1, "a")), rule: RuleDuplicate},
		{name: "equal names with c 0 and 7, another with 3", block: rulesLeaf(rulesE(h0, 2, 1, "a"), rulesE(rulesCookie(rulesHash, 3), 3, 1, "b"), rulesE(rulesCookie(rulesHash, 7), 4, 1, "a")), rule: RuleDuplicate},
		{name: "two names with c 0 and 5", block: rulesLeaf(rulesE(h0, 2, 1, "a"), rulesE(rulesCookie(rulesHash, 5), 3, 1, "b"))},
		{name: "an equal name with another hash", block: rulesLeaf(rulesE(h0, 2, 1, "a"), rulesE(next, 3, 1, "a"))},
		{name: "names that differ only in case", block: rulesLeaf(rulesE(h0, 2, 1, "a"), rulesE(h1, 3, 1, "A"))},
	}
	rulesRunLeaf(t, cases)
}

// TestRuleLeafEnd covers the two rules that come after the last entry. The sums of
// each case are possible, so that the block is judged and not the Expect.
func TestRuleLeafEnd(t *testing.T) {
	sound := rulesLeaf(rulesPair()...)
	three := rulesLeaf(append(rulesPair(), rulesE(rulesCookie(rulesHash, 2), 9, 1, "c"))...)
	roomy := rulesLeaf(rulesE(128, 2, 1, "abcdefghijkl"), rulesE(256, 3, 1, "abcdefghijkl"))

	cases := []rulesLeafCase{
		{name: "one zero byte after the last entry", block: rulesMore(sound, 0), rule: RuleEnd},
		{name: "one other byte after the last entry", block: rulesMore(sound, 'x'), rule: RuleEnd},
		{name: "a whole entry more than the count", block: rulesPatch(three, 6, 0, 2), rule: RuleEnd},

		{name: "the right sums", block: sound, said: Sum{Bytes: 41, Count: 2}},
		{name: "bytes one too low", block: sound, said: Sum{Bytes: 40, Count: 2}, rule: RuleChild},
		{name: "bytes one too high", block: sound, said: Sum{Bytes: 42, Count: 2}, rule: RuleChild},
		{name: "count one too low", block: sound, said: Sum{Bytes: 41, Count: 1}, rule: RuleChild},
		{name: "count one too high", block: roomy, said: Sum{Bytes: 60, Count: 3}, rule: RuleChild},
	}
	rulesRunLeaf(t, cases)
}

// TestRuleLeafOrder has two faults in each block. The first rule in the order of §9
// is named.
func TestRuleLeafOrder(t *testing.T) {
	sound := rulesLeaf(rulesPair()...)
	narrow := Range{Start: 1 << 20, Bits: 4}
	in := rulesCookie(1<<20+3, 0)
	h0, h1 := rulesCookie(rulesHash, 0), rulesCookie(rulesHash, 1)
	long := strings.Repeat("x", 30)
	double := rulesLeaf(rulesE(h0, 2, 1, "a"), rulesE(h1, 3, 1, "a"))

	cases := []rulesLeafCase{
		{name: "Length before Magic", block: rulesPatch(sound[:34], 0, 'X'), rule: RuleLength},
		{name: "Length before Version", block: rulesPatch(sound[:34], 4, 2), rule: RuleLength},
		{name: "Magic before Version", block: rulesPatch(sound, 3, 'X', 2), rule: RuleMagic},
		{name: "Version before Level", block: rulesPatch(sound, 4, 2, 1), rule: RuleVersion},
		{name: "Level before Count", block: rulesPatch(sound, 5, 1, 0, 0), rule: RuleLevel},
		{name: "Count before Reserved", block: rulesPatch(sound, 6, 0, 0, 1), rule: RuleCount},
		{name: "Reserved before Entry", block: rulesPatch(sound[:56], 8, 1), rule: RuleReserved},

		{name: "Entry before Cookie", block: rulesLeaf(rulesE(127, 2, 1, ""), rulesE(256, 3, 1, long)), rule: RuleEntry},
		{name: "Cookie before Order", block: rulesLeaf(rulesE(h0, 2, 1, "a"), rulesE(127, 3, 1, "b")), rule: RuleCookie},
		{name: "Order before Range", r: narrow, block: rulesLeaf(rulesE(in, 2, 1, "a"), rulesE(128, 3, 1, "b")), rule: RuleOrder},
		{name: "Range before Number", r: narrow, block: rulesOne(128, 0, 1, "a"), rule: RuleRange},
		{name: "Number before Type", block: rulesOne(h0, 0, 3, "a"), rule: RuleNumber},
		{name: "Type before Name", block: rulesOne(h0, 2, 3, "."), rule: RuleType},
		{name: "Name before Duplicate", block: rulesLeaf(rulesE(h0, 2, 1, "."), rulesE(h1, 3, 1, ".")), rule: RuleName},
		{name: "Duplicate before End", block: rulesMore(double, 0), rule: RuleDuplicate},
		{name: "End before Child", block: rulesMore(sound, 0), said: Sum{Bytes: 43, Count: 2}, rule: RuleEnd},

		{name: "an early Name before a later Cookie", block: rulesLeaf(rulesE(h0, 2, 1, "."), rulesE(0, 3, 1, "b")), rule: RuleName},
		{name: "an early Type before a later Entry", block: rulesLeaf(rulesE(h0, 2, 3, long), rulesE(h1, 3, 1, "")), rule: RuleType},
		{name: "an early Duplicate before a later Order", block: rulesLeaf(rulesE(h0, 2, 1, "a"), rulesE(h1, 3, 1, "a"), rulesE(h0, 4, 1, "b")), rule: RuleDuplicate},
	}
	rulesRunLeaf(t, cases)
}

// TestRuleNodeHeader covers the six rules that are judged before the children.
func TestRuleNodeHeader(t *testing.T) {
	a := rulesC(0x20, 0, 55, 0, 40000, 1000)
	b := rulesC(0x40, rulesHalf, 55, 0, 30000, 900)
	sound := rulesNode(1, a, b)
	lower := Range{Start: 0, Bits: 55}
	shortest := rulesNode(1, a)
	longest := rulesNode(1, rulesFullNode(1260)...)
	upper := rulesNode(2, rulesC(0x20, 0, 55, 700, 28000000, 700000), rulesC(0x40, rulesHalf, 55, 561, 22440000, 561000))
	four := []Child{
		rulesC(0x20, 0, 54, 0, 60, 2),
		rulesC(0x21, rulesQuarter, 54, 0, 60, 2),
		rulesC(0x22, rulesHalf, 54, 0, 60, 2),
		rulesC(0x23, rulesHalf+rulesQuarter, 54, 0, 60, 2),
	}
	five := []Child{
		rulesC(0x20, 0, 54, 0, 60, 2),
		rulesC(0x21, rulesQuarter, 54, 0, 60, 2),
		rulesC(0x22, rulesHalf, 54, 0, 60, 2),
		rulesC(0x23, rulesHalf+rulesQuarter, 53, 0, 60, 2),
		rulesC(0x24, rulesHalf+rulesQuarter+rulesEighth, 53, 0, 60, 2),
	}

	cases := []rulesNodeCase{
		{name: "sound at level 1", top: true, block: sound},
		{name: "sound at level 2", level: 2, top: true, block: upper},
		{name: "sound at level 3", level: 3, top: true, block: rulesPatch(upper, 5, 3)},

		{name: "length 0", top: true, block: nil, rule: RuleLength},
		{name: "length 16", top: true, block: sound[:16], rule: RuleLength},
		{name: "length 67", r: lower, block: shortest[:67], rule: RuleLength},
		{name: "length 68", r: lower, block: shortest},
		{name: "length 65536", top: true, block: longest},
		{name: "length 65537", top: true, block: rulesMore(longest, 0), rule: RuleLength},
		{name: "1261 children", top: true, block: rulesNode(1, rulesFullNode(1261)...), rule: RuleLength},
		{name: "small limit, 4 children", l: rulesSmall(), top: true, block: rulesNode(1, four...)},
		{name: "small limit, 5 children", l: rulesSmall(), top: true, block: rulesNode(1, five...), rule: RuleLength},

		{name: "magic of a leaf", top: true, block: rulesPatch(sound, 0, 'S', 'D', 'I', 'R'), rule: RuleMagic},
		{name: "magic with a wrong first byte", top: true, block: rulesPatch(sound, 0, 's'), rule: RuleMagic},

		{name: "version 0", top: true, block: rulesPatch(sound, 4, 0), rule: RuleVersion},
		{name: "version 2", top: true, block: rulesPatch(sound, 4, 2), rule: RuleVersion},
		{name: "version 255", top: true, block: rulesPatch(sound, 4, 255), rule: RuleVersion},
		{name: "version 2 at level 2", level: 2, top: true, block: rulesPatch(upper, 4, 2), rule: RuleVersion},

		{name: "level 0 in place of 1", top: true, block: rulesPatch(sound, 5, 0), rule: RuleLevel},
		{name: "level 2 in place of 1", top: true, block: rulesPatch(sound, 5, 2), rule: RuleLevel},
		{name: "level 1 in place of 2", level: 2, top: true, block: rulesPatch(upper, 5, 1), rule: RuleLevel},
		{name: "level 4 in place of 3", level: 3, top: true, block: rulesPatch(upper, 5, 4), rule: RuleLevel},

		{name: "count 0", top: true, block: rulesPatch(sound, 6, 0, 0), rule: RuleCount},
		{name: "count 1 for two children", top: true, block: rulesPatch(sound, 6, 0, 1), rule: RuleCount},
		{name: "count 3 for two children", top: true, block: rulesPatch(sound, 6, 0, 3), rule: RuleCount},
		{name: "count 1261 for 1260 children", top: true, block: rulesPatch(longest, 6, 0x04, 0xed), rule: RuleCount},
		{name: "one byte after the last child", top: true, block: rulesMore(sound, 0), rule: RuleCount},
		{name: "the last child one byte short", top: true, block: sound[:len(sound)-1], rule: RuleCount},

		{name: "reserved byte 0", top: true, block: rulesPatch(sound, 8, 1), rule: RuleReserved},
		{name: "reserved byte 1", top: true, block: rulesPatch(sound, 9, 1), rule: RuleReserved},
		{name: "reserved byte 2", top: true, block: rulesPatch(sound, 10, 1), rule: RuleReserved},
		{name: "reserved byte 3", top: true, block: rulesPatch(sound, 11, 1), rule: RuleReserved},
		{name: "reserved byte 4", top: true, block: rulesPatch(sound, 12, 1), rule: RuleReserved},
		{name: "reserved byte 5", top: true, block: rulesPatch(sound, 13, 1), rule: RuleReserved},
		{name: "reserved byte 6", top: true, block: rulesPatch(sound, 14, 1), rule: RuleReserved},
		{name: "reserved byte 7", top: true, block: rulesPatch(sound, 15, 0x80), rule: RuleReserved},
	}
	rulesRunNode(t, cases)
}

// TestRuleNodeChild covers the rules of one child but RuleSum.
func TestRuleNodeChild(t *testing.T) {
	a := rulesC(0x20, 0, 55, 0, 40000, 1000)
	b := rulesC(0x40, rulesHalf, 55, 0, 30000, 900)
	lower := Range{Start: 0, Bits: 55}
	upper := Range{Start: rulesHalf, Bits: 55}
	first := rulesC(0x20, 0, 54, 0, 40000, 1000)
	second := rulesC(0x40, rulesQuarter, 54, 0, 30000, 900)
	third := rulesC(0x60, rulesHalf, 54, 0, 40000, 1000)
	fourth := rulesC(0x80, rulesHalf+rulesQuarter, 54, 0, 30000, 900)

	hole := rulesNode(1, rulesC(0, 0, 55, 0, 40000, 1000), b)
	lastHole := rulesNode(1, a, rulesC(0, rulesHalf, 55, 0, 30000, 900))
	almost := rulesPatch(hole, 16+31, 1)

	cases := []rulesNodeCase{
		{name: "sound", top: true, block: rulesNode(1, a, b)},
		{name: "sound in the lower half", r: lower, block: rulesNode(1, first, second)},
		{name: "sound in the upper half", r: upper, block: rulesNode(1, third, fourth)},

		{name: "a zero name in the first child", top: true, block: hole, rule: RuleHole},
		{name: "a zero name in the last child", top: true, block: lastHole, rule: RuleHole},
		{name: "a name with one byte that is not zero", top: true, block: almost},

		{name: "bits 57", top: true, block: rulesNode(1, rulesC(0x20, 0, 57, 0, 40000, 1000), b), rule: RuleRange},
		{name: "bits 64", top: true, block: rulesNode(1, rulesC(0x20, 0, 64, 0, 40000, 1000), b), rule: RuleRange},
		{name: "bits 255", top: true, block: rulesNode(1, rulesC(0x20, 0, 255, 0, 40000, 1000), b), rule: RuleRange},
		{name: "start 1 with bits 55", top: true, block: rulesNode(1, rulesC(0x20, 1, 55, 0, 40000, 1000), b), rule: RuleRange},
		{name: "start at half of its length", top: true, block: rulesNode(1, rulesC(0x20, rulesQuarter, 55, 0, 40000, 1000), b), rule: RuleRange},
		{name: "start 7 with bits 1", top: true, block: rulesNode(1, rulesC(0x20, 7, 1, 0, 40000, 1000), b), rule: RuleRange},
		{name: "a range directly after the node", r: lower, block: rulesNode(1, first, third), rule: RuleRange},
		{name: "a range directly before the node", r: upper, block: rulesNode(1, second, third), rule: RuleRange},
		{name: "a range longer than the node", r: lower, block: rulesNode(1, rulesC(0x20, 0, 56, 0, 40000, 1000)), rule: RuleRange},
		{name: "the last two hashes", top: true, block: rulesNode(1, rulesC(0x20, rulesEnd-2, 0, 0, 40000, 1000), rulesC(0x40, rulesEnd-1, 0, 0, 30000, 900))},

		{name: "an equal start", top: true, block: rulesNode(1, a, rulesC(0x40, 0, 55, 0, 30000, 900)), rule: RuleOrder},
		{name: "an equal start with a shorter range", top: true, block: rulesNode(1, a, rulesC(0x40, 0, 54, 0, 30000, 900)), rule: RuleOrder},
		{name: "a lower start", top: true, block: rulesNode(1, b, a), rule: RuleOrder},
	}
	rulesRunNode(t, cases)
}

// TestRuleNodeSum covers each case of RuleSum. The second child is so large that Ω
// does not fit in any case.
func TestRuleNodeSum(t *testing.T) {
	one := func(nodes int, size uint64, count uint32) []byte {
		return rulesNode(1, rulesC(0x20, 0, 55, nodes, size, count), rulesC(0x40, rulesHalf, 55, 0, 65000, 1000))
	}
	two := func(nodes int, size uint64, count uint32) []byte {
		return rulesNode(2, rulesC(0x20, 0, 55, nodes, size, count), rulesC(0x40, rulesHalf, 55, 1260, 50400000, 1260000))
	}

	cases := []rulesNodeCase{
		{name: "level 1, count 0", top: true, block: one(0, 40000, 0), rule: RuleSum},
		{name: "level 1, count 0 and bytes 0", top: true, block: one(0, 0, 0), rule: RuleSum},
		{name: "level 1, bytes one too low", top: true, block: one(0, 1899, 100), rule: RuleSum},
		{name: "level 1, the least bytes", top: true, block: one(0, 1900, 100)},
		{name: "level 1, the most bytes", top: true, block: one(0, 27300, 100)},
		{name: "level 1, bytes one too high", top: true, block: one(0, 27301, 100), rule: RuleSum},
		{name: "level 1, nodes 1", top: true, block: one(1, 40000, 1000), rule: RuleSum},
		{name: "level 1, 65520 bytes", top: true, block: one(0, 65520, 1000)},
		{name: "level 1, 65521 bytes", top: true, block: one(0, 65521, 1000), rule: RuleSum},

		{name: "level 2, count 0", level: 2, top: true, block: two(5, 500, 0), rule: RuleSum},
		{name: "level 2, bytes one too low", level: 2, top: true, block: two(5, 94, 5), rule: RuleSum},
		{name: "level 2, the least bytes", level: 2, top: true, block: two(5, 95, 5)},
		{name: "level 2, the most bytes", level: 2, top: true, block: two(5, 1365, 5)},
		{name: "level 2, bytes one too high", level: 2, top: true, block: two(5, 1366, 5), rule: RuleSum},
		{name: "level 2, nodes 0", level: 2, top: true, block: two(0, 500, 5), rule: RuleSum},
		{name: "level 2, nodes 1", level: 2, top: true, block: two(1, 500, 5)},
		{name: "level 2, nodes above count", level: 2, top: true, block: two(6, 500, 5), rule: RuleSum},
		{name: "level 2, nodes 1260", level: 2, top: true, block: two(1260, 200000, 5000)},
		{name: "level 2, nodes 1261", level: 2, top: true, block: two(1261, 200000, 5000), rule: RuleSum},
		{name: "level 2, 65521 bytes", level: 2, top: true, block: two(5, 65521, 1000)},
	}
	rulesRunNode(t, cases)
}

// TestRuleNodeParent covers RuleChild. Each sum is possible.
func TestRuleNodeParent(t *testing.T) {
	lower := Range{Start: 0, Bits: 55}
	node := rulesNode(1, rulesC(0x20, 0, 54, 0, 40000, 1000), rulesC(0x40, rulesQuarter, 54, 0, 30000, 900))
	top := rulesNode(1, rulesC(0x20, 0, 55, 0, 40000, 1000), rulesC(0x40, rulesHalf, 55, 0, 30000, 900))

	cases := []rulesNodeCase{
		{name: "the right sums", r: lower, block: node, said: Sum{Nodes: 2, Bytes: 70000, Count: 1900}},
		{name: "one child too few", r: lower, block: node, said: Sum{Nodes: 1, Bytes: 70000, Count: 1900}, rule: RuleChild},
		{name: "one child too many", r: lower, block: node, said: Sum{Nodes: 3, Bytes: 70000, Count: 1900}, rule: RuleChild},
		{name: "bytes one too low", r: lower, block: node, said: Sum{Nodes: 2, Bytes: 69999, Count: 1900}, rule: RuleChild},
		{name: "bytes one too high", r: lower, block: node, said: Sum{Nodes: 2, Bytes: 70001, Count: 1900}, rule: RuleChild},
		{name: "count one too low", r: lower, block: node, said: Sum{Nodes: 2, Bytes: 70000, Count: 1899}, rule: RuleChild},
		{name: "count one too high", r: lower, block: node, said: Sum{Nodes: 2, Bytes: 70000, Count: 1901}, rule: RuleChild},

		{name: "top, nodes 0", top: true, block: top, said: Sum{Nodes: 0, Bytes: 70000, Count: 1900}},
		{name: "top, nodes 1", top: true, block: top, said: Sum{Nodes: 1, Bytes: 70000, Count: 1900}},
		{name: "top, nodes 1261", top: true, block: top, said: Sum{Nodes: 1261, Bytes: 70000, Count: 1900}},
		{name: "top, bytes one too high", top: true, block: top, said: Sum{Bytes: 70001, Count: 1900}, rule: RuleChild},
		{name: "top, count one too high", top: true, block: top, said: Sum{Bytes: 70000, Count: 1901}, rule: RuleChild},
		{name: "the counts pass 32 bits", level: 2, top: true, block: rulesNode(2, rulesMany()...), said: Sum{Bytes: 100000000000, Count: 400000000}, rule: RuleChild},
	}
	rulesRunNode(t, cases)
}

// TestRuleGrid follows the four steps of §9, by the decoder and by the encoder.
// With the small limits, 100 bytes fit in a leaf and 4 children in a node.
func TestRuleGrid(t *testing.T) {
	id := byte(0)
	leaf := func(start uint64, bits uint8, size uint64) Child {
		id++
		return rulesC(id, start, bits, 0, size, 2)
	}
	node := func(start uint64, bits uint8, nodes int) Child {
		id++
		return rulesC(id, start, bits, nodes, 500, 10)
	}
	big := func(start uint64, bits uint8, size uint64) Child {
		id++
		return rulesC(id, start, bits, 0, size, 1000)
	}
	wide := func(start uint64, bits uint8, nodes int) Child {
		id++
		return rulesC(id, start, bits, nodes, 4000000, 100000)
	}
	small, full := rulesSmall(), realLimits()
	lower := Range{Start: 0, Bits: 55}
	const h, q, e, end = rulesHalf, rulesQuarter, rulesEighth, rulesEnd

	cases := []struct {
		name     string
		l        limits
		level    int
		r        Range
		top      bool
		children []Child
		sound    bool
	}{
		{"Ω fits and is split", small, 1, Whole(), true, []Child{leaf(0, 55, 50), leaf(h, 55, 50)}, false},
		{"Ω is one byte too large", small, 1, Whole(), true, []Child{leaf(0, 55, 50), leaf(h, 55, 51)}, true},
		{"the lower half fits and is split", small, 1, Whole(), true, []Child{leaf(0, 54, 50), leaf(q, 54, 50), leaf(h, 55, 60)}, false},
		{"the lower half is one byte too large", small, 1, Whole(), true, []Child{leaf(0, 54, 50), leaf(q, 54, 51), leaf(h, 55, 60)}, true},
		{"the upper half fits and is split", small, 1, Whole(), true, []Child{leaf(0, 55, 60), leaf(h, 54, 50), leaf(h+q, 54, 50)}, false},
		{"a quarter fits and is split", small, 1, Whole(), true, []Child{leaf(0, 53, 50), leaf(e, 53, 50), leaf(q, 54, 60), leaf(h, 55, 60)}, false},
		{"a quarter is one byte too large", small, 1, Whole(), true, []Child{leaf(0, 53, 50), leaf(e, 53, 51), leaf(q, 54, 60), leaf(h, 55, 60)}, true},
		{"a child alone in a half is too short", small, 1, Whole(), true, []Child{leaf(0, 54, 60), leaf(h, 55, 60)}, false},
		{"a node that is not the top fits and is split", small, 1, lower, false, []Child{leaf(0, 54, 50), leaf(q, 54, 50)}, false},

		{"a child is Ω and another is in it", small, 1, Whole(), true, []Child{leaf(0, 56, 60), leaf(h, 55, 60)}, false},
		{"a child is in the lower one", small, 1, Whole(), true, []Child{leaf(0, 55, 60), leaf(q, 54, 60)}, false},
		{"a child is in the upper one", small, 1, Whole(), true, []Child{leaf(0, 55, 60), leaf(h, 55, 60), leaf(h+q, 54, 60)}, false},
		{"a single hash is in a longer child", small, 1, Whole(), true, []Child{leaf(0, 55, 60), leaf(5, 0, 60), leaf(h, 55, 60)}, false},

		{"a top node with one child", small, 1, Whole(), true, []Child{leaf(0, 56, 60)}, false},
		{"a top node with one short child", small, 1, Whole(), true, []Child{leaf(0, 55, 60)}, false},
		{"a top node of level 2 with one child", small, 2, Whole(), true, []Child{node(0, 56, 4)}, false},
		{"one child with the range of its node", small, 1, lower, false, []Child{leaf(0, 55, 60)}, true},
		{"one child shorter than its node", small, 1, lower, false, []Child{leaf(0, 54, 60)}, false},
		{"level 2, one child with the range of its node", small, 2, lower, false, []Child{node(0, 55, 4)}, true},
		{"level 2, one child shorter than its node", small, 2, lower, false, []Child{node(q, 54, 4)}, false},

		{"all children in the lower half", small, 1, Whole(), true, []Child{leaf(0, 54, 60), leaf(q, 54, 60)}, true},
		{"all children in the upper half", small, 1, Whole(), true, []Child{leaf(h, 54, 60), leaf(h+q, 54, 60)}, true},
		{"all children in the first 16 hashes", small, 1, Whole(), true, []Child{leaf(0, 3, 60), leaf(8, 3, 60)}, true},
		{"all children in the last 16 hashes", small, 1, Whole(), true, []Child{leaf(end-16, 3, 60), leaf(end-8, 3, 60)}, true},
		{"two single hashes", small, 1, Whole(), true, []Child{leaf(6, 0, 60), leaf(7, 0, 60)}, true},
		{"two single hashes that fit", small, 1, Whole(), true, []Child{leaf(6, 0, 50), leaf(7, 0, 50)}, false},
		{"not the top, all children far down", small, 1, lower, false, []Child{leaf(16, 3, 60), leaf(24, 3, 60)}, true},

		{"level 2, 4 nodes fit", small, 2, Whole(), true, []Child{node(0, 55, 2), node(h, 55, 2)}, false},
		{"level 2, 5 nodes do not fit", small, 2, Whole(), true, []Child{node(0, 55, 2), node(h, 55, 3)}, true},
		{"level 2, a half with 4 nodes fits", small, 2, Whole(), true, []Child{node(0, 54, 1), node(q, 54, 3), node(h, 55, 3)}, false},
		{"level 2, all children in one half", small, 2, Whole(), true, []Child{node(0, 54, 2), node(q, 54, 3)}, true},
		{"level 3, 4 nodes fit", small, 3, Whole(), true, []Child{node(0, 55, 1), node(h, 55, 3)}, false},
		{"level 3, 5 nodes do not fit", small, 3, Whole(), true, []Child{node(0, 55, 1), node(h, 55, 4)}, true},

		{"real limits, 65520 bytes fit", full, 1, Whole(), true, []Child{big(0, 55, 32760), big(h, 55, 32760)}, false},
		{"real limits, 65521 bytes do not fit", full, 1, Whole(), true, []Child{big(0, 55, 32760), big(h, 55, 32761)}, true},
		{"real limits, 1260 nodes fit", full, 2, Whole(), true, []Child{wide(0, 55, 630), wide(h, 55, 630)}, false},
		{"real limits, 1261 nodes do not fit", full, 2, Whole(), true, []Child{wide(0, 55, 630), wide(h, 55, 631)}, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			p := rulesNode(byte(c.level), c.children...)
			_, err := decodeNode(p, rulesNodeExpect(c.level, c.r, c.top, p, c.l), c.l)
			made, encodeErr := encodeNode(c.level, c.r, c.top, c.children, c.l)
			if !c.sound {
				rulesRefused(t, err, RuleGrid)
				rulesInvalid(t, encodeErr)
				return
			}
			if err != nil {
				t.Errorf("ADR 0066 §9: a sound node is refused: %v", err)
			}
			if encodeErr != nil {
				t.Errorf("ADR 0066 §11: encodeNode refuses a sound node: %v", encodeErr)
			} else if !bytes.Equal(made, p) {
				t.Errorf("ADR 0066 §2: encodeNode\n got %x\nwant %x", made, p)
			}
		})
	}
}

// TestRuleNodeOrder has two faults in each block. The first rule in the order of §9
// is named.
func TestRuleNodeOrder(t *testing.T) {
	a := rulesC(0x20, 0, 55, 0, 40000, 1000)
	b := rulesC(0x40, rulesHalf, 55, 0, 30000, 900)
	sound := rulesNode(1, a, b)
	holed := rulesNode(1, rulesC(0, 0, 55, 0, 40000, 1000), b)
	fits := rulesNode(1, rulesC(0x20, 0, 55, 0, 30000, 1000), b)

	cases := []rulesNodeCase{
		{name: "Length before Magic", top: true, block: rulesPatch(sound[:67], 0, 'X'), rule: RuleLength},
		{name: "Length before Version", top: true, block: rulesPatch(sound[:67], 4, 2), rule: RuleLength},
		{name: "Magic before Version", top: true, block: rulesPatch(sound, 3, 'R', 2), rule: RuleMagic},
		{name: "Version before Level", top: true, block: rulesPatch(sound, 4, 2, 2), rule: RuleVersion},
		{name: "Level before Count", top: true, block: rulesPatch(sound, 5, 2, 0, 0), rule: RuleLevel},
		{name: "Count before Reserved", top: true, block: rulesPatch(sound, 6, 0, 3, 1), rule: RuleCount},
		{name: "Reserved before Hole", top: true, block: rulesPatch(holed, 8, 1), rule: RuleReserved},

		{name: "Hole before Range", top: true, block: rulesNode(1, rulesC(0, 0, 57, 0, 40000, 1000), b), rule: RuleHole},
		{name: "Range before Order", top: true, block: rulesNode(1, b, rulesC(0x20, 1, 54, 0, 40000, 1000)), rule: RuleRange},
		{name: "Order before Sum", top: true, block: rulesNode(1, b, rulesC(0x20, 0, 55, 0, 40000, 0)), rule: RuleOrder},
		{name: "Sum before Grid", top: true, block: rulesNode(1, rulesC(0x20, 0, 55, 0, 1899, 100), b), rule: RuleSum},
		{name: "Grid before Child", top: true, block: fits, said: Sum{Bytes: 60001, Count: 1901}, rule: RuleGrid},

		{name: "an early Sum before a later Hole", top: true, block: rulesNode(1, rulesC(0x20, 0, 55, 0, 40000, 0), rulesC(0, rulesHalf, 55, 0, 30000, 900)), rule: RuleSum},
		{name: "an early Range before a later Hole", top: true, block: rulesNode(1, rulesC(0x20, 1, 55, 0, 40000, 1000), rulesC(0, rulesHalf, 55, 0, 30000, 900)), rule: RuleRange},
		{name: "a later Sum before the Grid", top: true, block: rulesNode(1, rulesC(0x20, 0, 56, 0, 40000, 1000), rulesC(0x40, rulesHalf, 55, 1, 30000, 900)), rule: RuleSum},
	}
	rulesRunNode(t, cases)
}

// TestRuleExpectLeaf gives a sound leaf with an Expect that no block can meet
// (§11).
func TestRuleExpectLeaf(t *testing.T) {
	p := rulesLeaf(rulesPair()...)
	right := Sum{Bytes: 41, Count: 2}
	if _, err := decodeLeaf(p, Expect{Range: Whole(), Sum: right}, realLimits()); err != nil {
		t.Fatalf("ADR 0066 §9: the sound leaf is refused: %v", err)
	}
	cases := []struct {
		name string
		want Expect
	}{
		{"level 1", Expect{Level: 1, Range: Whole(), Sum: right}},
		{"level 1, with sums of level 1", Expect{Level: 1, Range: Whole(), Sum: Sum{Nodes: 1, Bytes: 41, Count: 2}}},
		{"level -1", Expect{Level: -1, Range: Whole(), Sum: right}},
		{"range with 57 bits", Expect{Range: Range{Start: 0, Bits: 57}, Sum: right}},
		{"range with 255 bits", Expect{Range: Range{Start: 0, Bits: 255}, Sum: right}},
		{"range with a start that is no multiple", Expect{Range: Range{Start: 1, Bits: 55}, Sum: right}},
		{"range after the last hash", Expect{Range: Range{Start: rulesEnd, Bits: 0}, Sum: right}},
		{"count 0", Expect{Range: Whole(), Sum: Sum{Bytes: 41, Count: 0}}},
		{"the zero Sum", Expect{Range: Whole()}},
		{"41 bytes for 3 entries", Expect{Range: Whole(), Sum: Sum{Bytes: 41, Count: 3}}},
		{"547 bytes for 2 entries", Expect{Range: Whole(), Sum: Sum{Bytes: 547, Count: 2}}},
		{"65521 bytes", Expect{Range: Whole(), Sum: Sum{Bytes: 65521, Count: 1000}}},
		{"nodes 1", Expect{Range: Whole(), Sum: Sum{Nodes: 1, Bytes: 41, Count: 2}}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := decodeLeaf(p, c.want, realLimits())
			rulesInvalid(t, err)
		})
	}
}

// TestRuleExpectNode is the same for a node.
func TestRuleExpectNode(t *testing.T) {
	p := rulesNode(1, rulesC(0x20, 0, 54, 0, 40000, 1000), rulesC(0x40, rulesQuarter, 54, 0, 30000, 900))
	lower := Range{Start: 0, Bits: 55}
	right := Sum{Nodes: 2, Bytes: 70000, Count: 1900}
	if _, err := decodeNode(p, Expect{Level: 1, Range: lower, Sum: right}, realLimits()); err != nil {
		t.Fatalf("ADR 0066 §9: the sound node is refused: %v", err)
	}
	cases := []struct {
		name string
		want Expect
	}{
		{"level 0", Expect{Level: 0, Range: lower, Sum: right}},
		{"level 0, with sums of level 0", Expect{Level: 0, Range: lower, Sum: Sum{Nodes: 0, Bytes: 41, Count: 2}}},
		{"level 4", Expect{Level: 4, Range: lower, Sum: right}},
		{"level -1", Expect{Level: -1, Range: lower, Sum: right}},
		{"level 257", Expect{Level: 257, Range: lower, Sum: right}},
		{"range with 57 bits", Expect{Level: 1, Range: Range{Start: 0, Bits: 57}, Sum: right}},
		{"range with a start that is no multiple", Expect{Level: 1, Range: Range{Start: 1, Bits: 55}, Sum: right}},
		{"range after the last hash", Expect{Level: 1, Range: Range{Start: rulesEnd, Bits: 55}, Sum: right}},
		{"count 0", Expect{Level: 1, Range: lower, Sum: Sum{Nodes: 2, Bytes: 70000, Count: 0}}},
		{"bytes one too low", Expect{Level: 1, Range: lower, Sum: Sum{Nodes: 2, Bytes: 36099, Count: 1900}}},
		{"bytes one too high", Expect{Level: 1, Range: lower, Sum: Sum{Nodes: 2, Bytes: 518701, Count: 1900}}},
		{"nodes 0", Expect{Level: 1, Range: lower, Sum: Sum{Nodes: 0, Bytes: 70000, Count: 1900}}},
		{"nodes 1261", Expect{Level: 1, Range: lower, Sum: Sum{Nodes: 1261, Bytes: 70000, Count: 1900}}},
		{"nodes above count", Expect{Level: 1, Range: lower, Sum: Sum{Nodes: 3, Bytes: 100, Count: 2}}},
		{"top, count 0", Expect{Level: 1, Range: Whole(), Top: true, Sum: Sum{Bytes: 70000, Count: 0}}},
		{"top, bytes one too low", Expect{Level: 1, Range: Whole(), Top: true, Sum: Sum{Bytes: 36099, Count: 1900}}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := decodeNode(p, c.want, realLimits())
			rulesInvalid(t, err)
		})
	}
}

// TestRuleEncodeLeaf shows that the encoder refuses what the decoder would refuse
// (§11).
func TestRuleEncodeLeaf(t *testing.T) {
	whole, full := Whole(), realLimits()
	small := limits{leaf: 64, node: 4, group: 2}
	narrow := Range{Start: 1 << 20, Bits: 4}
	h0, h1 := rulesCookie(rulesHash, 0), rulesCookie(rulesHash, 1)
	one := func(cookie, number uint64, typ vfs.FileType, name string) []Entry {
		return []Entry{rulesE(cookie, number, typ, name)}
	}
	// 239 of the longest entries and two of 137 bytes have 65,521 bytes.
	over := append(rulesFull()[:239],
		rulesE(rulesCookie(300, 0), 300, 1, strings.Repeat("x", 119)),
		rulesE(rulesCookie(301, 0), 301, 1, strings.Repeat("x", 119)))

	cases := []struct {
		name    string
		l       limits
		r       Range
		entries []Entry
		sound   bool
	}{
		{"sound", full, whole, rulesPair(), true},
		{"65520 bytes", full, whole, rulesFull(), true},
		{"65521 bytes", full, whole, over, false},
		{"small limit, 64 bytes", small, whole, []Entry{rulesE(128, 2, 1, strings.Repeat("x", 14)), rulesE(256, 3, 1, strings.Repeat("y", 14))}, true},
		{"small limit, 65 bytes", small, whole, []Entry{rulesE(128, 2, 1, strings.Repeat("x", 14)), rulesE(256, 3, 1, strings.Repeat("y", 15))}, false},

		{"no entries, nil", full, whole, nil, false},
		{"no entries, empty", full, whole, []Entry{}, false},
		{"the zero Entry", full, whole, []Entry{{}}, false},
		{"a name of 0 bytes", full, whole, one(h0, 2, 1, ""), false},
		{"a name of 255 bytes", full, whole, one(h0, 2, 1, strings.Repeat("x", 255)), true},
		{"a name of 256 bytes", full, whole, one(h0, 2, 1, strings.Repeat("x", 256)), false},
		{"a name of 257 bytes", full, whole, one(h0, 2, 1, strings.Repeat("x", 257)), false},

		{"cookie 127", full, whole, one(127, 2, 1, "a"), false},
		{"cookie 128", full, whole, one(128, 2, 1, "a"), true},
		{"cookie 2^63 - 1", full, whole, one(1<<63-1, 2, 1, "a"), true},
		{"cookie 2^63", full, whole, one(1<<63, 2, 1, "a"), false},

		{"an equal cookie", full, whole, []Entry{rulesE(h0, 2, 1, "a"), rulesE(h0, 3, 1, "b")}, false},
		{"a lower cookie", full, whole, []Entry{rulesE(h1, 2, 1, "a"), rulesE(h0, 3, 1, "b")}, false},

		{"the hash before the range", full, narrow, one(rulesCookie(1<<20-1, 127), 2, 1, "a"), false},
		{"the first hash of the range", full, narrow, one(rulesCookie(1<<20, 0), 2, 1, "a"), true},
		{"the last hash of the range", full, narrow, one(rulesCookie(1<<20+15, 127), 2, 1, "a"), true},
		{"the hash after the range", full, narrow, one(rulesCookie(1<<20+16, 0), 2, 1, "a"), false},
		{"a range with 57 bits", full, Range{Start: 0, Bits: 57}, rulesPair(), false},
		{"a range with a start that is no multiple", full, Range{Start: 1, Bits: 55}, rulesPair(), false},

		{"number 0", full, whole, one(h0, 0, 1, "a"), false},
		{"number 1", full, whole, one(h0, 1, 1, "a"), false},
		{"number 2^39 - 1", full, whole, one(h0, 1<<39-1, 1, "a"), true},
		{"number 2^39", full, whole, one(h0, 1<<39, 1, "a"), false},

		{"type 0", full, whole, one(h0, 2, 0, "a"), false},
		{"type 2", full, whole, one(h0, 2, 2, "a"), true},
		{"type 3", full, whole, one(h0, 2, 3, "a"), false},
		{"type 4", full, whole, one(h0, 2, 4, "a"), false},
		{"type 6", full, whole, one(h0, 2, 6, "a"), false},
		{"type 7", full, whole, one(h0, 2, 7, "a"), false},
		{"type 255", full, whole, one(h0, 2, 255, "a"), false},
		{"type 257, whose low byte is 1", full, whole, one(h0, 2, 257, "a"), false},

		{"the name dot", full, whole, one(h0, 2, 1, "."), false},
		{"the name dot dot", full, whole, one(h0, 2, 1, ".."), false},
		{"the name dot dot dot", full, whole, one(h0, 2, 1, "..."), true},
		{"a name with a slash", full, whole, one(h0, 2, 1, "a/b"), false},
		{"a name with NUL", full, whole, one(h0, 2, 1, "a\x00b"), false},
		{"a name that is not UTF-8", full, whole, one(h0, 2, 1, "\xff\xfe"), true},

		{"two equal names with one hash", full, whole, []Entry{rulesE(h0, 2, 1, "a"), rulesE(h1, 3, 1, "a")}, false},
		{"an equal name with another hash", full, whole, []Entry{rulesE(128, 2, 1, "a"), rulesE(h0, 3, 1, "a")}, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := encodeLeaf(c.r, c.entries, c.l)
			if !c.sound {
				rulesInvalid(t, err)
				return
			}
			if err != nil {
				t.Fatalf("ADR 0066 §11: encodeLeaf refuses sound entries: %v", err)
			}
			if !bytes.Equal(got, rulesLeaf(c.entries...)) {
				t.Error("ADR 0066 §2: encodeLeaf did not give the bytes of the tables")
			}
		})
	}
}

// TestRuleEncodeNode is the same for a node. TestRuleGrid has the cases of
// RuleGrid.
func TestRuleEncodeNode(t *testing.T) {
	whole := Whole()
	lower := Range{Start: 0, Bits: 55}
	a := rulesC(0x20, 0, 55, 0, 40000, 1000)
	b := rulesC(0x40, rulesHalf, 55, 0, 30000, 900)
	// one and two put a child beside one that is so large that Ω does not fit.
	one := func(c Child) []Child {
		return []Child{c, rulesC(0x40, rulesHalf, 55, 0, 65000, 1000)}
	}
	two := func(c Child) []Child {
		return []Child{c, rulesC(0x40, rulesHalf, 55, 1260, 50400000, 1260000)}
	}
	high := two(rulesC(0x20, 0, 55, 5, 500, 5))

	cases := []struct {
		name     string
		level    int
		r        Range
		top      bool
		children []Child
		sound    bool
	}{
		{"sound at level 1", 1, whole, true, []Child{a, b}, true},
		{"sound at level 2", 2, whole, true, high, true},
		{"sound at level 3", 3, whole, true, high, true},
		{"level 0", 0, whole, true, []Child{a, b}, false},
		{"level 4", 4, whole, true, high, false},
		{"level -1", -1, whole, true, high, false},
		{"level 257, whose low byte is 1", 257, whole, true, []Child{a, b}, false},

		{"no children, nil", 1, whole, true, nil, false},
		{"no children, empty", 1, lower, false, []Child{}, false},
		{"1260 children", 1, whole, true, rulesFullNode(1260), true},
		{"1261 children", 1, whole, true, rulesFullNode(1261), false},

		{"a zero name", 1, whole, true, []Child{a, rulesC(0, rulesHalf, 55, 0, 30000, 900)}, false},

		{"bits 57", 1, whole, true, one(rulesC(0x20, 0, 57, 0, 40000, 1000)), false},
		{"a start that is no multiple", 1, whole, true, one(rulesC(0x20, 1, 55, 0, 40000, 1000)), false},
		{"a range outside the node", 1, lower, false, []Child{rulesC(0x20, 0, 54, 0, 40000, 1000), b}, false},
		{"a range longer than the node", 1, lower, false, []Child{rulesC(0x20, 0, 56, 0, 40000, 1000)}, false},
		{"a start of 2^56, whose low bytes are 0", 1, lower, false, []Child{rulesC(0x20, rulesEnd, 55, 0, 40000, 1000)}, false},
		{"a node whose range has 57 bits", 1, Range{Start: 0, Bits: 57}, true, []Child{a, b}, false},
		{"a node whose start is no multiple", 1, Range{Start: 1, Bits: 55}, false, []Child{rulesC(0x20, 1, 55, 0, 40000, 1000)}, false},

		{"an equal start", 1, whole, true, []Child{a, rulesC(0x40, 0, 54, 0, 30000, 900)}, false},
		{"a lower start", 1, whole, true, []Child{b, a}, false},

		{"level 1, count 0", 1, whole, true, one(rulesC(0x20, 0, 55, 0, 40000, 0)), false},
		{"level 1, bytes one too low", 1, whole, true, one(rulesC(0x20, 0, 55, 0, 1899, 100)), false},
		{"level 1, bytes one too high", 1, whole, true, one(rulesC(0x20, 0, 55, 0, 27301, 100)), false},
		{"level 1, nodes 1", 1, whole, true, one(rulesC(0x20, 0, 55, 1, 40000, 1000)), false},
		{"level 1, nodes -1", 1, whole, true, one(rulesC(0x20, 0, 55, -1, 40000, 1000)), false},
		{"level 1, nodes 65536, whose low bytes are 0", 1, whole, true, one(rulesC(0x20, 0, 55, 65536, 40000, 1000)), false},
		{"level 1, 65520 bytes", 1, whole, true, one(rulesC(0x20, 0, 55, 0, 65520, 1000)), true},
		{"level 1, 65521 bytes", 1, whole, true, one(rulesC(0x20, 0, 55, 0, 65521, 1000)), false},

		{"level 2, count 0", 2, whole, true, two(rulesC(0x20, 0, 55, 5, 500, 0)), false},
		{"level 2, bytes one too low", 2, whole, true, two(rulesC(0x20, 0, 55, 5, 94, 5)), false},
		{"level 2, bytes one too high", 2, whole, true, two(rulesC(0x20, 0, 55, 5, 1366, 5)), false},
		{"level 2, bytes above 2^48", 2, whole, true, two(rulesC(0x20, 0, 55, 5, 1<<48+500, 5)), false},
		{"level 2, nodes 0", 2, whole, true, two(rulesC(0x20, 0, 55, 0, 500, 5)), false},
		{"level 2, nodes -1", 2, whole, true, two(rulesC(0x20, 0, 55, -1, 500, 5)), false},
		{"level 2, nodes above count", 2, whole, true, two(rulesC(0x20, 0, 55, 6, 500, 5)), false},
		{"level 2, nodes 1261", 2, whole, true, two(rulesC(0x20, 0, 55, 1261, 200000, 5000)), false},
		{"level 2, more than 2^32 - 1 entries together", 2, whole, true, rulesMany(), false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := encodeNode(c.level, c.r, c.top, c.children, realLimits())
			if !c.sound {
				rulesInvalid(t, err)
				return
			}
			if err != nil {
				t.Fatalf("ADR 0066 §11: encodeNode refuses sound children: %v", err)
			}
			if !bytes.Equal(got, rulesNode(byte(c.level), c.children...)) {
				t.Error("ADR 0066 §2: encodeNode did not give the bytes of the tables")
			}
		})
	}
}

// TestRuleEncodeNodeLimit has three children on a sound grid. A limit of 3 accepts
// them, and a limit of 2 does not (§2, and RuleCount of §9).
func TestRuleEncodeNodeLimit(t *testing.T) {
	children := []Child{
		rulesC(0x20, 0, 54, 0, 40000, 1000),
		rulesC(0x40, rulesQuarter, 54, 0, 40000, 1000),
		rulesC(0x60, rulesHalf, 55, 0, 40000, 1000),
	}
	if _, err := encodeNode(1, Whole(), true, children, limits{leaf: 65520, node: 3, group: 128}); err != nil {
		t.Fatalf("ADR 0066 §9: encodeNode refuses three children with a limit of 3: %v", err)
	}
	_, err := encodeNode(1, Whole(), true, children, limits{leaf: 65520, node: 2, group: 128})
	rulesInvalid(t, err)
}
