package tree_test

// Test 4 of ADR 0064 §13, each rule of a node alone and two at a time, with the
// RuleLevel part of test 7. Also Rule, MalformedError and the texts of §12.

import (
	"bytes"
	"fmt"
	"strings"
	"testing"

	"strata/internal/block"
	"strata/internal/seal"
	"strata/internal/tree"
)

// soundEntries are three entries that every layout with leaves of 4096 bytes
// accepts at level, as the end of a file: a name, a hole, and a short name.
func soundEntries(level int) []rawEntry {
	if level == 0 {
		return []rawEntry{rawLeaf(0x10, 4096), rawHole(8192), rawLeaf(0x50, 100)}
	}
	return []rawEntry{rawChild(0x10, 16_384, 8192, 0x0003), rawHole(8192), rawChild(0x50, 100, 100, 0x0001)}
}

// topOf is what DecodeNode is given for a top node of entries, with their right
// sum.
func topOf(level int, last bool, entries []rawEntry) tree.Expect {
	return tree.Expect{Level: level, Span: rawSpanOf(entries), Last: last, Top: true}
}

// soundNode is the node of soundEntries, after a check that it is accepted.
func soundNode(t *testing.T, l tree.Layout, level int) ([]byte, tree.Expect) {
	t.Helper()
	entries := soundEntries(level)
	p, want := rawNode(byte(level), entries...), topOf(level, true, entries)
	accepted(t, l, p, want)
	return p, want
}

// entryFault is a sound node, and one entry that makes it break rule.
type entryFault struct {
	what  string
	l     tree.Layout
	level int
	last  bool
	sound []rawEntry
	at    int
	bad   rawEntry
	rule  tree.Rule
}

// run checks that the sound node is accepted, and the faulty one refused. The
// expected span is the right sum for both.
func (f entryFault) run(t *testing.T) {
	t.Helper()
	accepted(t, f.l, rawNode(byte(f.level), f.sound...), topOf(f.level, f.last, f.sound))
	entries := replaced(f.sound, f.at, f.bad)
	refused(t, f.l, rawNode(byte(f.level), entries...), topOf(f.level, f.last, entries), f.rule)
}

// replaced is a copy of entries with entry at replaced by e.
func replaced(entries []rawEntry, at int, e rawEntry) []rawEntry {
	entries = append([]rawEntry(nil), entries...)
	entries[at] = e
	return entries
}

// soundCase is a node that is accepted with its right sum.
type soundCase struct {
	what    string
	l       tree.Layout
	level   int
	last    bool
	entries []rawEntry
}

func (c soundCase) run(t *testing.T) {
	t.Helper()
	n := accepted(t, c.l, rawNode(byte(c.level), c.entries...), topOf(c.level, c.last, c.entries))
	if n.Len() != len(c.entries) {
		t.Errorf("Len() = %d, want %d (ADR 0064 §10)", n.Len(), len(c.entries))
	}
}

// TestRuleLength covers RuleLength of ADR 0064 §8: a node has 56 to 65,536
// bytes. One entry above the largest count is above that, at every level.
func TestRuleLength(t *testing.T) {
	l := dataLayout(t, 8192)
	small := rawNode(0, rawLeaf(0x10, 1))
	one := tree.Expect{Span: 1, Last: true, Top: true}
	accepted(t, l, small, one)

	for level := 0; level < tree.MaxDepth; level++ {
		limit := nodeLimit(level)
		entries := rawOf(manyEntries(level, limit, noHole))
		full, want := rawNode(byte(level), entries...), topOf(level, true, entries)
		over := rawOf(manyEntries(level, limit+1, noHole))
		for _, tc := range []struct {
			what string
			p    []byte
			want tree.Expect
		}{
			{"nil", nil, want},
			{"empty", []byte{}, want},
			{"16 bytes", full[:16], want},
			{"55 bytes", full[:55], want},
			{"65537 bytes", append(bytes.Clone(full), make([]byte, 65_537-len(full))...), want},
			{fmt.Sprintf("%d entries", limit+1), rawNode(byte(level), over...), topOf(level, true, over)},
		} {
			t.Run(fmt.Sprintf("level %d, %s", level, tc.what), func(t *testing.T) {
				refused(t, l, tc.p, tc.want, tree.RuleLength)
			})
		}
		t.Run(fmt.Sprintf("level %d, %d entries", level, limit), func(t *testing.T) {
			accepted(t, l, full, want)
		})
	}
	t.Run("55 bytes of a node of 56", func(t *testing.T) {
		refused(t, l, small[:55], one, tree.RuleLength)
	})
}

// headerFault is one change of a sound node.
type headerFault struct {
	what   string
	change func(p []byte)
}

// runHeaderFaults checks that each fault of a sound node of each level is
// refused by rule.
func runHeaderFaults(t *testing.T, rule tree.Rule, faults []headerFault) {
	t.Helper()
	l := dataLayout(t, 4096)
	for level := 0; level < tree.MaxDepth; level++ {
		p, want := soundNode(t, l, level)
		for _, f := range faults {
			t.Run(fmt.Sprintf("level %d, %s", level, f.what), func(t *testing.T) {
				refused(t, l, changed(p, f.change), want, rule)
			})
		}
	}
}

// TestRuleMagic covers RuleMagic of ADR 0064 §8: each byte of SIND counts.
func TestRuleMagic(t *testing.T) {
	var faults []headerFault
	for i := range 4 {
		faults = append(faults,
			headerFault{fmt.Sprintf("byte %d with another bit", i), func(p []byte) { p[i] ^= 1 }},
			headerFault{fmt.Sprintf("byte %d in lower case", i), func(p []byte) { p[i] |= 0x20 }},
		)
	}
	runHeaderFaults(t, tree.RuleMagic, faults)
}

// TestRuleVersion covers RuleVersion of ADR 0064 §8, and test 34 of ADR 0067 §13:
// only version 1 is known. refused checks the Version of the error, and that it
// matches seal.ErrNewer and not ErrMalformed.
func TestRuleVersion(t *testing.T) {
	var faults []headerFault
	for _, v := range []byte{0, 2, 255} {
		faults = append(faults, headerFault{fmt.Sprintf("version %d", v), func(p []byte) { p[4] = v }})
	}
	runHeaderFaults(t, tree.RuleVersion, faults)
}

// TestRuleLevel covers RuleLevel of ADR 0064 §8, and the part of test 7 of §13
// that needs no fetch: a node that names itself comes back with the level it
// has, where one lower is due, so every level but the expected one is refused.
func TestRuleLevel(t *testing.T) {
	l := dataLayout(t, 4096)
	for have := 0; have < tree.MaxDepth; have++ {
		p, _ := soundNode(t, l, have)
		for expected := 0; expected < tree.MaxDepth; expected++ {
			if have == expected {
				continue
			}
			t.Run(fmt.Sprintf("a sound node of level %d, where %d is due", have, expected), func(t *testing.T) {
				refused(t, l, p, topOf(expected, true, soundEntries(have)), tree.RuleLevel)
			})
		}
	}
	for level := 0; level < tree.MaxDepth; level++ {
		p, want := soundNode(t, l, level)
		for _, b := range []byte{0, 1, 2, 3, 255} {
			if int(b) == level {
				continue
			}
			t.Run(fmt.Sprintf("level byte %d, where %d is due", b, level), func(t *testing.T) {
				refused(t, l, changed(p, func(p []byte) { p[5] = b }), want, tree.RuleLevel)
			})
		}
	}
}

// TestRuleCount covers RuleCount of ADR 0064 §8: the count is not 0, and gives
// the length with entries of 40 bytes at level 0 and of 50 above.
func TestRuleCount(t *testing.T) {
	var faults []headerFault
	for _, n := range []int{0, 2, 4, 65_535} {
		faults = append(faults, headerFault{fmt.Sprintf("count %d for 3 entries", n), func(p []byte) { setCount(p, n) }})
	}
	runHeaderFaults(t, tree.RuleCount, faults)

	l := dataLayout(t, 4096)
	two := []rawEntry{rawLeaf(0x10, 4096), rawLeaf(0x30, 4096)}
	short := rawNode(0, two...)
	accepted(t, l, short, topOf(0, true, two))
	two[0].used, two[0].shape = 4096, 1
	two[1].used, two[1].shape = 4096, 1
	long := rawNode(1, two...)
	accepted(t, l, long, topOf(1, true, two))
	t.Run("level 1 with entries of 40 bytes", func(t *testing.T) {
		refused(t, l, changed(short, func(p []byte) { p[5] = 1 }), topOf(1, true, two), tree.RuleCount)
	})
	t.Run("level 0 with entries of 50 bytes", func(t *testing.T) {
		refused(t, l, changed(long, func(p []byte) { p[5] = 0 }), topOf(0, true, two), tree.RuleCount)
	})
}

// TestRuleReserved covers RuleReserved of ADR 0064 §8: each of the 8 bytes.
func TestRuleReserved(t *testing.T) {
	var faults []headerFault
	for i := 8; i < 16; i++ {
		faults = append(faults,
			headerFault{fmt.Sprintf("byte %d is 1", i), func(p []byte) { p[i] = 1 }},
			headerFault{fmt.Sprintf("byte %d is 128", i), func(p []byte) { p[i] = 128 }},
		)
	}
	runHeaderFaults(t, tree.RuleReserved, faults)
}

// TestRuleSpan covers RuleSpan of ADR 0064 §8: no span is 0, only the last entry
// of the file is below the layout's least, and only a leaf has a largest span,
// which is one slot.
func TestRuleSpan(t *testing.T) {
	l4, l8, inode := dataLayout(t, 4096), dataLayout(t, 8192), tree.InodeFileLayout()
	short := soundEntries(0)
	whole := []rawEntry{rawLeaf(0x10, 4096), rawHole(8192), rawLeaf(0x50, 4096)}
	wholeHole := []rawEntry{rawLeaf(0x10, 4096), rawHole(4096)}
	eights := []rawEntry{rawLeaf(0x10, 8192), rawLeaf(0x30, 8192)}
	inodeLeaves := []rawEntry{rawLeaf(0x10, 65_536), rawHole(65_536), rawLeaf(0x50, 65_536)}

	faults := []entryFault{
		{"a leaf of 0", l4, 0, true, short, 0, rawLeaf(0x10, 0), tree.RuleSpan},
		{"a hole of 0", l4, 0, true, short, 1, rawHole(0), tree.RuleSpan},
		{"a last leaf of 0", l4, 0, true, short, 2, rawLeaf(0x50, 0), tree.RuleSpan},
		{"a last hole of 0", l4, 0, true, wholeHole, 1, rawHole(0), tree.RuleSpan},
		{"a leaf of 4095", l4, 0, true, short, 0, rawLeaf(0x10, 4095), tree.RuleSpan},
		{"a hole of 4095", l4, 0, true, short, 1, rawHole(4095), tree.RuleSpan},
		{"a leaf of 1", l4, 0, true, short, 0, rawLeaf(0x10, 1), tree.RuleSpan},
		{"a last leaf of 4095, not at the end of the file", l4, 0, false, whole, 2, rawLeaf(0x50, 4095), tree.RuleSpan},
		{"a last hole of 4095, not at the end of the file", l4, 0, false, wholeHole, 1, rawHole(4095), tree.RuleSpan},
		{"a last hole of 1, not at the end of the file", l4, 0, false, wholeHole, 1, rawHole(1), tree.RuleSpan},
		{"a leaf of 4097 with slots of 4096", l4, 0, true, short, 0, rawLeaf(0x10, 4097), tree.RuleSpan},
		{"a last leaf of 4097 with slots of 4096", l4, 0, true, short, 2, rawLeaf(0x50, 4097), tree.RuleSpan},
		{"a leaf of 4095 with slots of 8192", l8, 0, true, eights, 0, rawLeaf(0x10, 4095), tree.RuleSpan},
		{"a leaf of 8193", l8, 0, true, eights, 0, rawLeaf(0x10, 8193), tree.RuleSpan},
		{"a last leaf of 8193", l8, 0, true, eights, 1, rawLeaf(0x30, 8193), tree.RuleSpan},
		{"a last leaf of 8193, not at the end of the file", l8, 0, false, eights, 1, rawLeaf(0x30, 8193), tree.RuleSpan},

		{"inode file, a leaf of 65535", inode, 0, true, inodeLeaves, 0, rawLeaf(0x10, 65_535), tree.RuleSpan},
		{"inode file, a hole of 65535", inode, 0, true, inodeLeaves, 1, rawHole(65_535), tree.RuleSpan},
		{"inode file, a leaf of 4096", inode, 0, true, inodeLeaves, 0, rawLeaf(0x10, 4096), tree.RuleSpan},
		{"inode file, a last leaf of 65535, not at the end of the file", inode, 0, false, inodeLeaves, 2,
			rawLeaf(0x50, 65_535), tree.RuleSpan},
		{"inode file, a leaf of 65537", inode, 0, true, inodeLeaves, 0, rawLeaf(0x10, 65_537), tree.RuleSpan},
		{"inode file, a last leaf of 65537", inode, 0, true, inodeLeaves, 2, rawLeaf(0x50, 65_537), tree.RuleSpan},
	}
	cases := []soundCase{
		{"leaves and holes of 4096", l4, 0, false, []rawEntry{rawLeaf(0x10, 4096), rawHole(4096), rawLeaf(0x30, 4096)}},
		{"a last leaf of 1", l4, 0, true, []rawEntry{rawLeaf(0x10, 4096), rawLeaf(0x30, 1)}},
		{"a last hole of 1", l4, 0, true, []rawEntry{rawLeaf(0x10, 4096), rawHole(1)}},
		{"a hole far above a slot", l4, 0, true, []rawEntry{rawHole(1 << 40), rawLeaf(0x30, 1)}},
		{"leaves of 8192", l8, 0, false, eights},
		{"leaves of 4096 with slots of 8192", l8, 0, false, whole},
		{"inode file, leaves and holes of 65536", inode, 0, false, inodeLeaves},
		{"inode file, a last leaf of 1", inode, 0, true, []rawEntry{rawLeaf(0x10, 65_536), rawLeaf(0x30, 1)}},
		{"inode file, a last hole of 1", inode, 0, true, []rawEntry{rawLeaf(0x10, 65_536), rawHole(1)}},
	}
	for level := 1; level < tree.MaxDepth; level++ {
		at := func(what string) string {
			return fmt.Sprintf("level %d, %s", level, what)
		}
		sound := soundEntries(level)
		inner := []rawEntry{rawChild(0x10, 4096, 1, 1), rawHole(4096), rawChild(0x30, 4096, 1, 1)}
		innerHole := []rawEntry{rawChild(0x10, 4096, 1, 1), rawHole(4096)}
		inodeNodes := []rawEntry{rawChild(0x10, 65_536, 1, 1), rawHole(65_536), rawChild(0x30, 65_536, 1, 1)}
		faults = append(faults,
			entryFault{at("a child of 0"), l4, level, true, sound, 0, rawChild(0x10, 0, 1, 1), tree.RuleSpan},
			entryFault{at("a hole of 0"), l4, level, true, sound, 1, rawHole(0), tree.RuleSpan},
			entryFault{at("a last child of 0"), l4, level, true, sound, 2, rawChild(0x50, 0, 1, 1), tree.RuleSpan},
			entryFault{at("a child of 4095"), l4, level, true, sound, 0, rawChild(0x10, 4095, 1, 1), tree.RuleSpan},
			entryFault{at("a hole of 4095"), l4, level, true, sound, 1, rawHole(4095), tree.RuleSpan},
			entryFault{at("a last child of 4095, not at the end of the file"), l4, level, false, inner, 2,
				rawChild(0x30, 4095, 1, 1), tree.RuleSpan},
			entryFault{at("a last hole of 4095, not at the end of the file"), l4, level, false, innerHole, 1,
				rawHole(4095), tree.RuleSpan},
			entryFault{at("inode file, a child of 65535"), inode, level, true, inodeNodes, 0,
				rawChild(0x10, 65_535, 1, 1), tree.RuleSpan},
			entryFault{at("inode file, a hole of 65535"), inode, level, true, inodeNodes, 1, rawHole(65_535),
				tree.RuleSpan},
		)
		cases = append(cases,
			soundCase{at("a last child of 1"), l4, level, true,
				[]rawEntry{rawChild(0x10, 4096, 1, 1), rawChild(0x30, 1, 1, 1)}},
			soundCase{at("a last hole of 1"), l4, level, true, []rawEntry{rawChild(0x10, 4096, 1, 1), rawHole(1)}},
			soundCase{at("a child and a hole far above a slot"), l4, level, false,
				[]rawEntry{rawChild(0x10, 1<<40, 1, 1), rawHole(1 << 41)}},
			soundCase{at("inode file, a child far above a slot"), inode, level, true,
				[]rawEntry{rawChild(0x10, 1<<40, 1, 1), rawChild(0x30, 1, 1, 1)}},
		)
	}
	for _, f := range faults {
		t.Run(f.what, f.run)
	}
	for _, c := range cases {
		t.Run(c.what, c.run)
	}
}

// TestRuleHoles covers RuleHoles of ADR 0064 §8: no two holes are adjacent, and
// not every entry is a hole.
func TestRuleHoles(t *testing.T) {
	l := dataLayout(t, 4096)
	for level := 0; level < tree.MaxDepth; level++ {
		sound := soundEntries(level)
		ends := replaced(replaced(sound, 0, rawHole(4096)), 2, rawHole(1))
		ends[1] = soundEntries(level)[0]
		for _, f := range []entryFault{
			{"two adjacent holes at the start", l, level, true, sound, 0, rawHole(4096), tree.RuleHoles},
			{"two adjacent holes at the end", l, level, true, sound, 2, rawHole(100), tree.RuleHoles},
			{"one hole alone", l, level, true, sound[:1], 0, rawHole(4096), tree.RuleHoles},
		} {
			t.Run(fmt.Sprintf("level %d, %s", level, f.what), f.run)
		}
		c := soundCase{"a hole at both ends", l, level, true, ends}
		t.Run(fmt.Sprintf("level %d, %s", level, c.what), c.run)
	}
}

// TestRuleSum covers RuleSum of ADR 0064 §8: the spans sum to exactly the
// expected span, and no sum can wrap.
func TestRuleSum(t *testing.T) {
	l := dataLayout(t, 4096)
	for level := 0; level < tree.MaxDepth; level++ {
		p, want := soundNode(t, l, level)
		sum := want.Span
		for _, span := range []uint64{0, 1, sum - 1, sum + 1, maxSpan} {
			t.Run(fmt.Sprintf("level %d, spans of %d where %d is due", level, sum, span), func(t *testing.T) {
				lie := want
				lie.Span = span
				refused(t, l, p, lie, tree.RuleSum)
			})
		}

		entry := func(first byte, span uint64) rawEntry {
			if level == 0 {
				return rawLeaf(first, span)
			}
			return rawChild(first, span, 1, 1)
		}
		t.Run(fmt.Sprintf("level %d, the sum that wraps", level), func(t *testing.T) {
			wraps := []rawEntry{
				entry(0x10, wrappingSpans[0]),
				rawHole(wrappingSpans[1]),
				entry(0x30, wrappingSpans[2]),
				entry(0x50, wrappingSpans[3]),
			}
			refused(t, l, rawNode(byte(level), wraps...), tree.Expect{Level: level, Span: 8192, Last: true, Top: true},
				tree.RuleSum)
		})
		t.Run(fmt.Sprintf("level %d, a sum of 2^62", level), func(t *testing.T) {
			largest := []rawEntry{entry(0x10, 4096), rawHole(maxSpan - 4096)}
			accepted(t, l, rawNode(byte(level), largest...),
				tree.Expect{Level: level, Span: maxSpan, Last: true, Top: true})
		})
	}
}

// TestRuleShape covers RuleShape of ADR 0064 §8: the last 10 bytes of an entry
// above level 0 are zero for a hole, and possible for a node.
func TestRuleShape(t *testing.T) {
	l := dataLayout(t, 4096)
	for level := 1; level < tree.MaxDepth; level++ {
		sound := soundEntries(level)
		limit := uint16(nodeLimit(level - 1))
		const span = 16_384

		faults := []entryFault{
			{"a hole with used 1", l, level, true, sound, 1, rawEntry{span: 8192, used: 1}, tree.RuleShape},
			{"used 0", l, level, true, sound, 0, rawChild(0x10, span, 0, 3), tree.RuleShape},
			{"used of the span + 1", l, level, true, sound, 0, rawChild(0x10, span, span+1, 3), tree.RuleShape},
			{"0 entries", l, level, true, sound, 0, rawChild(0x10, span, 1, 0), tree.RuleShape},
			{"0 entries with a hole at both ends", l, level, true, sound, 0, rawChild(0x10, span, 1, 0xc000), tree.RuleShape},
			{"one entry above the largest count", l, level, true, sound, 0, rawChild(0x10, span, 1, limit+1), tree.RuleShape},
			{"2047 entries", l, level, true, sound, 0, rawChild(0x10, span, 1, 2047), tree.RuleShape},
			{"the last entry with used 0", l, level, true, sound, 2, rawChild(0x50, 100, 0, 1), tree.RuleShape},
		}
		for bit := range 16 {
			faults = append(faults, entryFault{fmt.Sprintf("a hole with bit %d of the shape", bit), l, level, true, sound, 1,
				rawEntry{span: 8192, shape: 1 << bit}, tree.RuleShape})
		}
		for bit := 11; bit <= 13; bit++ {
			faults = append(faults, entryFault{fmt.Sprintf("a node with bit %d of the shape", bit), l, level, true, sound, 0,
				rawChild(0x10, span, 1, 1<<bit|3), tree.RuleShape})
		}
		for _, f := range faults {
			t.Run(fmt.Sprintf("level %d, %s", level, f.what), f.run)
		}

		for _, tc := range []struct {
			what  string
			used  uint64
			shape uint16
		}{
			{"used 1", 1, 3},
			{"used of the span", span, 3},
			{"1 entry", 1, 1},
			{"the largest count", 1, limit},
			{"the largest count with a hole at both ends", 1, limit | 0xc000},
			{"1 entry with a hole at the start", 1, 0x8001},
			{"1 entry with a hole at the end", 1, 0x4001},
			{"1 entry with a hole at both ends", 1, 0xc001},
		} {
			c := soundCase{tc.what, l, level, true, replaced(sound, 0, rawChild(0x10, span, tc.used, tc.shape))}
			t.Run(fmt.Sprintf("level %d, %s", level, c.what), c.run)
		}
	}
}

// TestTwoFaults covers the order of ADR 0064 §8: of two faults, the first is
// reported. The rules up to RuleReserved come first, then those of one pass
// over the entries, then those after the last entry.
func TestTwoFaults(t *testing.T) {
	l := dataLayout(t, 4096)
	p0, want0 := soundNode(t, l, 0)
	zeroSpan := func(p []byte) { clear(p[48:56]) }
	wrongChild := tree.Shape{Used: 1, Entries: 77}
	badShape := rawChild(0x30, 4096, 1, 0)

	for _, tc := range []struct {
		what string
		p    []byte
		want tree.Expect
		rule tree.Rule
	}{
		{"55 bytes, all zero", make([]byte, 55), want0, tree.RuleLength},
		{"55 bytes, and version", changed(p0[:55], func(p []byte) { p[4] = 2 }), want0, tree.RuleLength},
		{"65537 bytes, and version", changed(append(bytes.Clone(p0), make([]byte, 65_537-len(p0))...),
			func(p []byte) { p[4] = 2 }), want0, tree.RuleLength},
		{"magic and version", changed(p0, func(p []byte) { p[0], p[4] = 'X', 2 }), want0, tree.RuleMagic},
		{"version and level", changed(p0, func(p []byte) { p[4], p[5] = 2, 1 }), want0, tree.RuleVersion},
		{"version and count", changed(p0, func(p []byte) { p[4], p[7] = 2, 9 }), want0, tree.RuleVersion},
		{"version and reserved", changed(p0, func(p []byte) { p[4], p[8] = 2, 1 }), want0, tree.RuleVersion},
		{"version and a span of 0", changed(p0, func(p []byte) { p[4] = 2; zeroSpan(p) }), want0, tree.RuleVersion},
		{"version, and nothing after it is as in version 1", changed(p0, func(p []byte) {
			copy(p[4:], bytes.Repeat([]byte{0xff}, len(p)-4))
		}), want0, tree.RuleVersion},
		{"level and count", changed(p0, func(p []byte) { p[5], p[7] = 1, 9 }), want0, tree.RuleLevel},
		{"count and reserved", changed(p0, func(p []byte) { p[7], p[8] = 9, 1 }), want0, tree.RuleCount},
		{"reserved and a span of 0", changed(p0, func(p []byte) { p[8] = 1; zeroSpan(p) }), want0, tree.RuleReserved},
		{"the second of two adjacent holes is below the least span",
			rawNode(0, rawLeaf(0x10, 4096), rawHole(4096), rawHole(4095), rawLeaf(0x30, 4096)),
			tree.Expect{Span: 16_383, Last: true, Top: true}, tree.RuleSpan},
		{"the second of two adjacent holes is above what is left",
			rawNode(0, rawLeaf(0x10, 4096), rawHole(4096), rawHole(8192)),
			tree.Expect{Span: 12_288, Last: true, Top: true}, tree.RuleHoles},
		{"one entry is above what is left, and has a bad shape field",
			rawNode(1, rawChild(0x10, 4096, 1, 1), rawChild(0x30, 8192, 1, 0)),
			tree.Expect{Level: 1, Span: 8192, Last: true, Top: true}, tree.RuleSum},
		{"a hole is above what is left, and has used 1",
			rawNode(1, rawChild(0x10, 4096, 1, 1), rawEntry{span: 8192, used: 1}),
			tree.Expect{Level: 1, Span: 8192, Last: true, Top: true}, tree.RuleSum},
		{"the second of two adjacent holes has used 1",
			rawNode(1, rawChild(0x10, 4096, 1, 1), rawHole(4096), rawEntry{span: 4096, used: 1}),
			tree.Expect{Level: 1, Span: 12_288, Last: true, Top: true}, tree.RuleHoles},
		{"a hole has a span of 0, and used 1",
			rawNode(1, rawChild(0x10, 4096, 1, 1), rawEntry{used: 1}, rawChild(0x50, 4096, 1, 1)),
			tree.Expect{Level: 1, Span: 8192, Last: true, Top: true}, tree.RuleSpan},
		{"entry 0 has a bad shape field, entry 1 a span of 0",
			rawNode(1, badShape, rawHole(0), rawChild(0x50, 4096, 1, 1)),
			tree.Expect{Level: 1, Span: 8192, Last: true, Top: true}, tree.RuleShape},
		{"the last entry has a bad shape field, and the sum is too small",
			rawNode(1, rawChild(0x10, 4096, 1, 1), badShape),
			tree.Expect{Level: 1, Span: 8193, Last: true, Top: true}, tree.RuleShape},
		{"one hole alone, and the sum is too small",
			rawNode(0, rawHole(4096)),
			tree.Expect{Span: 4097, Last: true, Top: true}, tree.RuleSum},
		{"one hole alone, and a wrong Child",
			rawNode(0, rawHole(4096)),
			tree.Expect{Span: 4096, Last: true, Child: wrongChild}, tree.RuleHoles},
		{"the sum is too small, and a wrong Child",
			rawNode(0, rawLeaf(0x10, 4096)),
			tree.Expect{Span: 4097, Last: true, Child: wrongChild}, tree.RuleSum},
	} {
		t.Run(tc.what, func(t *testing.T) {
			refused(t, l, tc.p, tc.want, tc.rule)
		})
	}
}

// TestDecodeNodeJudgesItsArgumentsFirst covers ADR 0064 §10 and The test
// surface: a level or a span out of range is ErrInvalid, before anything of the
// plaintext is judged.
func TestDecodeNodeJudgesItsArgumentsFirst(t *testing.T) {
	l := dataLayout(t, 4096)
	p, sound := soundNode(t, l, 0)
	for _, in := range []struct {
		what string
		p    []byte
	}{
		{"nil", nil},
		{"55 zero bytes", make([]byte, 55)},
		{"a wrong magic", changed(p, func(p []byte) { p[0] = 'X' })},
		{"a level byte of 3", changed(p, func(p []byte) { p[5] = 3 })},
		{"a sound node", p},
	} {
		for _, bad := range []struct {
			what   string
			change func(*tree.Expect)
		}{
			{"level -1", func(e *tree.Expect) { e.Level = -1 }},
			{"level 3", func(e *tree.Expect) { e.Level = 3 }},
			{"span 2^62 + 1", func(e *tree.Expect) { e.Span = maxSpan + 1 }},
			{"span 2^64 - 1", func(e *tree.Expect) { e.Span = 1<<64 - 1 }},
		} {
			t.Run(in.what+", "+bad.what, func(t *testing.T) {
				want := sound
				bad.change(&want)
				n, err := l.DecodeNode(in.p, want)
				wantInvalid(t, err)
				wantZeroNode(t, n)
			})
		}
	}
	t.Run("a span of 2^62 is in range", func(t *testing.T) {
		refused(t, l, nil, tree.Expect{Span: maxSpan, Top: true}, tree.RuleLength)
	})
}

// TestRules covers Rule of ADR 0064 §12 and The test surface: the numbers, and
// the texts, which are the names of the constants without Rule.
func TestRules(t *testing.T) {
	for i, tc := range []struct {
		rule tree.Rule
		text string
	}{
		{0, "Rule(0)"},
		{tree.RuleLength, "Length"},
		{tree.RuleMagic, "Magic"},
		{tree.RuleVersion, "Version"},
		{tree.RuleLevel, "Level"},
		{tree.RuleCount, "Count"},
		{tree.RuleReserved, "Reserved"},
		{tree.RuleSpan, "Span"},
		{tree.RuleHoles, "Holes"},
		{tree.RuleSum, "Sum"},
		{tree.RuleShape, "Shape"},
		{tree.RuleChild, "Child"},
		{tree.RuleRootSize, "RootSize"},
		{tree.RuleRootDepth, "RootDepth"},
		{tree.RuleRootShape, "RootShape"},
		{tree.RuleRootUsed, "RootUsed"},
		{tree.RuleRootInline, "RootInline"},
		{tree.RuleLeaf, "Leaf"},
		{18, "Rule(18)"},
	} {
		if int(tc.rule) != i {
			t.Errorf("the number of the rule %s is %d, want %d (ADR 0064, The test surface)", tc.text, uint8(tc.rule), i)
		}
		if got := tc.rule.String(); got != tc.text {
			t.Errorf("rule %d prints as %q, want %q (ADR 0064 §12)", i, got, tc.text)
		}
	}
	if got := tree.Rule(255).String(); got != "Rule(255)" {
		t.Errorf("rule 255 prints as %q, want %q (ADR 0064, The test surface)", got, "Rule(255)")
	}
}

// TestMalformedError covers ADR 0064 §12, and test 34 of ADR 0067 §13: the texts
// with and without a Ref, and that the error wraps seal.ErrNewer for RuleVersion, and
// ErrMalformed for every other rule.
func TestMalformedError(t *testing.T) {
	hex := strings.Repeat("0f", 32)
	n := seal.Name(bytes.Repeat([]byte{0x0f}, 32))
	node := block.Ref{Kind: seal.KindIndirect, Name: n}
	for _, tc := range []struct {
		err  *tree.MalformedError
		want string
	}{
		{&tree.MalformedError{Rule: tree.RuleMagic}, "malformed tree: rule Magic"},
		{&tree.MalformedError{Rule: tree.RuleRootInline}, "malformed tree: rule RootInline"},
		{&tree.MalformedError{Ref: block.Ref{Kind: seal.KindIndirect, Name: n}, Rule: tree.RuleMagic},
			"malformed tree: m/" + hex + " (indirect): rule Magic"},
		{&tree.MalformedError{Ref: block.Ref{Kind: seal.KindData, Name: n}, Rule: tree.RuleLeaf},
			"malformed tree: b/" + hex + " (data): rule Leaf"},
		{&tree.MalformedError{Ref: block.Ref{Kind: seal.KindInodeFile, Name: n}, Rule: tree.RuleLeaf},
			"malformed tree: m/" + hex + " (inode-file): rule Leaf"},
		{&tree.MalformedError{Rule: tree.RuleVersion}, "the block has version 0, which this release of strata does not know"},
		{&tree.MalformedError{Rule: tree.RuleVersion, Version: 2},
			"the block has version 2, which this release of strata does not know"},
		{&tree.MalformedError{Ref: node, Rule: tree.RuleVersion},
			"m/" + hex + " (indirect) has version 0, which this release of strata does not know"},
		{&tree.MalformedError{Ref: node, Rule: tree.RuleVersion, Version: 2},
			"m/" + hex + " (indirect) has version 2, which this release of strata does not know"},
		{&tree.MalformedError{Ref: node, Rule: tree.RuleVersion, Version: 255},
			"m/" + hex + " (indirect) has version 255, which this release of strata does not know"},
	} {
		if got := tc.err.Error(); got != tc.want {
			t.Errorf("Error() = %q, want %q (ADR 0064 §12, ADR 0067 §3)", got, tc.want)
		}
	}

	for rule := tree.RuleLength; rule <= tree.RuleLeaf; rule++ {
		want := tree.ErrMalformed
		if rule == tree.RuleVersion {
			want = seal.ErrNewer
		}
		for _, ref := range []block.Ref{{}, node, {Kind: seal.KindData, Name: n}, {Kind: seal.KindInodeFile, Name: n}} {
			err := &tree.MalformedError{Ref: ref, Rule: rule}
			if got := err.Unwrap(); got != want {
				t.Errorf("Unwrap() for the rule %v and the Ref %v = %v, want %v (ADR 0067 §12)", rule, ref, got, want)
			}
			wantSort(t, err)
		}
	}
}

// TestErrorTexts covers the exported errors of ADR 0064 §12.
func TestErrorTexts(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
		want string
	}{
		{"ErrMalformed", tree.ErrMalformed, "malformed tree"},
		{"ErrLayout", tree.ErrLayout, "the tree has a shape that this release cannot change"},
		{"ErrTooLarge", tree.ErrTooLarge, "the size is above the largest of a file"},
		{"ErrMismatch", tree.ErrMismatch, "the new tree does not match the change"},
		{"ErrInvalid", tree.ErrInvalid, "invalid argument"},
	} {
		if got := tc.err.Error(); got != tc.want {
			t.Errorf("%s has the text %q, want %q (ADR 0064 §12)", tc.name, got, tc.want)
		}
	}
}

// TestConstants covers the constants of ADR 0064 §10.
func TestConstants(t *testing.T) {
	for _, tc := range []struct {
		name      string
		got, want int
	}{
		{"LeafEntries", tree.LeafEntries, 1638},
		{"UpperEntries", tree.UpperEntries, 1310},
		{"MaxDepth", tree.MaxDepth, 3},
		{"InlineSize", tree.InlineSize, 108},
		{"MinSpan", tree.MinSpan, 4096},
	} {
		if tc.got != tc.want {
			t.Errorf("%s = %d, want %d (ADR 0064 §10)", tc.name, tc.got, tc.want)
		}
	}
}
