package tree_test

// Tests 2, 3 and 8 of ADR 0064 §13: the round trip, what EncodeNode refuses,
// and Node.Shape with RuleChild. Also Node, Entry and Entry.Hole.

import (
	"bytes"
	"fmt"
	"math"
	"slices"
	"sync"
	"testing"

	"strata/internal/seal"
	"strata/internal/tree"
)

// TestRoundTrip covers test 2 of ADR 0064 §13: decoding gives back what was
// encoded, for counts 1, 2, one below the largest and the largest, at each
// level. The bytes are those of the format of §1, and each call gives a slice
// of its own.
func TestRoundTrip(t *testing.T) {
	l := dataLayout(t, 8192)
	for level := 0; level < tree.MaxDepth; level++ {
		size := 50
		if level == 0 {
			size = 40
		}
		for _, count := range []int{1, 2, nodeLimit(level) - 1, nodeLimit(level)} {
			for _, holes := range []struct {
				what string
				is   func(int) bool
			}{
				{"all named", noHole},
				{"every second one a hole", oddHoles},
				{"every second one a hole, from the first", evenHoles},
			} {
				if count == 1 && holes.is(0) != holes.is(1) {
					continue
				}
				t.Run(fmt.Sprintf("level %d, %d entries, %s", level, count, holes.what), func(t *testing.T) {
					entries := manyEntries(level, count, holes.is)
					before := slices.Clone(entries)

					p, err := tree.EncodeNode(level, entries)
					if err != nil {
						t.Fatalf("EncodeNode = %v, want nil (ADR 0064 §10)", err)
					}
					if !slices.Equal(entries, before) {
						t.Errorf("EncodeNode changed its entries (ADR 0064, The test surface)")
					}
					if want := 16 + size*count; len(p) != want {
						t.Errorf("EncodeNode gives %d bytes, want %d (ADR 0064 §1)", len(p), want)
					}
					if !bytes.Equal(p, rawNode(byte(level), rawOf(entries)...)) {
						t.Errorf("EncodeNode does not give the bytes of the format (ADR 0064 §1)")
					}

					again, err := tree.EncodeNode(level, entries)
					if err != nil || !bytes.Equal(again, p) {
						t.Fatalf("a second EncodeNode gives other bytes, or the error %v (ADR 0064 §10)", err)
					}
					for i := range again {
						again[i] ^= 0xff
					}
					if !bytes.Equal(p, rawNode(byte(level), rawOf(entries)...)) {
						t.Errorf("changing the slice of one call changed that of another: EncodeNode gives a new slice each " +
							"time (ADR 0064, The test surface)")
					}

					n := accepted(t, l, p, tree.Expect{Level: level, Span: spanOf(entries), Last: true, Top: true})
					if n.Len() != count {
						t.Errorf("Len() = %d, want %d (ADR 0064 §10)", n.Len(), count)
					}
					if !slices.Equal(entriesOf(n), entries) {
						t.Errorf("the decoded entries are not the encoded ones (ADR 0064 §13, test 2)")
					}
				})
			}
		}
	}
}

// encodeCase is one call of EncodeNode.
type encodeCase struct {
	what    string
	level   int
	entries []tree.Entry
}

// oneFieldShapes are the shapes with one field that is not zero.
var oneFieldShapes = []tree.Shape{{Used: 1}, {Entries: 1}, {HoleFirst: true}, {HoleLast: true}}

// wrappingSpans are the spans of the sum that wraps (ADR 0064 §13): added
// without a check, they give 8192.
var wrappingSpans = [4]uint64{4096, 1<<64 - 4096, 4096, 4096}

// TestEncodeNodeRefuses covers test 3 of ADR 0064 §13: each case of the comment
// of EncodeNode in §10 is ErrInvalid, with a nil slice.
func TestEncodeNodeRefuses(t *testing.T) {
	var cases []encodeCase
	add := func(level int, entries []tree.Entry, format string, args ...any) {
		cases = append(cases, encodeCase{fmt.Sprintf("level %d: ", level) + fmt.Sprintf(format, args...), level, entries})
	}
	one := tree.Shape{Used: 4096, Entries: 1}

	for _, level := range []int{-1, 3, math.MinInt, math.MaxInt} {
		add(level, []tree.Entry{leaf(0x10, 4096)}, "a level out of range, with a leaf")
		add(level, []tree.Entry{child(0x10, 4096, one)}, "a level out of range, with a node")
	}
	for level := 0; level < tree.MaxDepth; level++ {
		sound := func(first byte, span uint64) tree.Entry {
			if level == 0 {
				return leaf(first, span)
			}
			return child(first, span, tree.Shape{Used: 1, Entries: 1})
		}
		add(level, nil, "nil entries")
		add(level, []tree.Entry{}, "empty entries")
		add(level, manyEntries(level, nodeLimit(level)+1, noHole), "one entry more than the largest count")
		add(level, []tree.Entry{sound(0x10, 0), sound(0x30, 4096)}, "a name with a span of 0")
		add(level, []tree.Entry{hole(0), sound(0x30, 4096)}, "a hole with a span of 0")
		add(level, []tree.Entry{sound(0x10, 4096), hole(0)}, "a last hole with a span of 0")
		add(level, []tree.Entry{hole(4096), hole(4096), sound(0x10, 4096)}, "two adjacent holes at the start")
		add(level, []tree.Entry{sound(0x10, 4096), hole(4096), hole(4096)}, "two adjacent holes at the end")
		add(level, []tree.Entry{hole(4096)}, "one hole alone")
		add(level, []tree.Entry{sound(0x10, maxSpan+1)}, "one span of 2^62 + 1")
		add(level, []tree.Entry{sound(0x10, maxSpan), sound(0x30, 1)}, "a sum of 2^62 + 1")
		add(level, []tree.Entry{sound(0x10, 1), hole(maxSpan)}, "a sum of 2^62 + 1 with a hole")
		add(level, []tree.Entry{
			sound(0x10, wrappingSpans[0]),
			hole(wrappingSpans[1]),
			sound(0x30, wrappingSpans[2]),
			sound(0x50, wrappingSpans[3]),
		}, "the sum that wraps")
		for _, s := range oneFieldShapes {
			bad := hole(8192)
			bad.Child = s
			add(level, []tree.Entry{sound(0x10, 4096), bad}, "a hole with the Child %+v", s)
			if level == 0 {
				add(level, []tree.Entry{child(0x10, 4096, s)}, "a leaf with the Child %+v", s)
			}
		}
		if level == 0 {
			continue
		}
		add(level, []tree.Entry{child(0x10, 8192, tree.Shape{Used: 0, Entries: 1})}, "Child.Used 0")
		add(level, []tree.Entry{child(0x10, 8192, tree.Shape{Used: 8193, Entries: 1})}, "Child.Used of the span + 1")
		for _, n := range []int{math.MinInt, -1, 0, nodeLimit(level-1) + 1, 2049, 65_537} {
			add(level, []tree.Entry{child(0x10, 8192, tree.Shape{Used: 1, Entries: n})}, "Child.Entries %d", n)
		}
	}

	for _, tc := range cases {
		t.Run(tc.what, func(t *testing.T) {
			p, err := tree.EncodeNode(tc.level, tc.entries)
			wantInvalid(t, err)
			if p != nil {
				t.Errorf("EncodeNode gives %d bytes with its error, want nil (ADR 0064, The test surface)", len(p))
			}
		})
	}
}

// TestEncodeNodeAccepts covers test 3 of ADR 0064 §13 from the other side: the
// values next to those that EncodeNode refuses, and what it does not judge. It
// does not know the layout, and it accepts a number of entries with ends that
// it cannot have (The test surface).
func TestEncodeNodeAccepts(t *testing.T) {
	one := tree.Shape{Used: 1, Entries: 1}
	cases := []encodeCase{
		{"level 0: one span of 2^62", 0, []tree.Entry{leaf(0x10, maxSpan)}},
		{"level 0: a sum of 2^62", 0, []tree.Entry{leaf(0x10, 4096), hole(maxSpan - 4096)}},
		{"level 0: a first span of 1", 0, []tree.Entry{leaf(0x10, 1), leaf(0x30, 4096)}},
		{"level 0: a first hole of 1", 0, []tree.Entry{hole(1), leaf(0x30, 4096)}},
		{"level 0: a hole at both ends", 0, []tree.Entry{hole(4096), leaf(0x30, 4096), hole(4096)}},
	}
	for level := 1; level < tree.MaxDepth; level++ {
		add := func(what string, entries ...tree.Entry) {
			cases = append(cases, encodeCase{fmt.Sprintf("level %d: %s", level, what), level, entries})
		}
		add("a sum of 2^62", child(0x10, 4096, one), hole(maxSpan-4096))
		add("a first span of 1", child(0x10, 1, one), child(0x30, 4096, one))
		add("a hole at both ends", hole(4096), child(0x10, 4096, one), hole(4096))
		add("Child.Used 1", child(0x10, 8192, one))
		add("Child.Used of the span", child(0x10, 8192, tree.Shape{Used: 8192, Entries: 1}))
		add("the largest Child.Entries", child(0x10, 8192, tree.Shape{Used: 1, Entries: nodeLimit(level - 1)}))
		add("1 entry and HoleFirst", child(0x10, 8192, tree.Shape{Used: 1, Entries: 1, HoleFirst: true}))
	}
	for _, tc := range cases {
		t.Run(tc.what, func(t *testing.T) {
			p, err := tree.EncodeNode(tc.level, tc.entries)
			if err != nil {
				t.Fatalf("EncodeNode = %v, want nil (ADR 0064 §10)", err)
			}
			if want := rawNode(byte(tc.level), rawOf(tc.entries)...); !bytes.Equal(p, want) {
				t.Errorf("EncodeNode = %x, want %x (ADR 0064 §1)", p, want)
			}
		})
	}
}

// TestNodeShapeIsWhatRuleChildAccepts covers test 8 of ADR 0064 §13:
// Node.Shape is what the parent's entry must say. With Top false, DecodeNode
// accepts that Child, and refuses one with any field wrong by RuleChild. With
// Top true it does not look at Child.
func TestNodeShapeIsWhatRuleChildAccepts(t *testing.T) {
	l := dataLayout(t, 4096)
	for _, tc := range []struct {
		what    string
		level   int
		entries []rawEntry
		shape   tree.Shape
	}{
		{"level 0, no hole at an end", 0,
			[]rawEntry{rawLeaf(0x10, 4096), rawHole(8192), rawLeaf(0x30, 100)},
			tree.Shape{Used: 4196, Entries: 3}},
		{"level 0, begins with a hole", 0,
			[]rawEntry{rawHole(8192), rawLeaf(0x10, 4096), rawLeaf(0x30, 4096)},
			tree.Shape{Used: 8192, Entries: 3, HoleFirst: true}},
		{"level 0, ends with a hole", 0,
			[]rawEntry{rawLeaf(0x10, 4096), rawHole(4096), rawLeaf(0x30, 4096), rawHole(12_288)},
			tree.Shape{Used: 8192, Entries: 4, HoleLast: true}},
		{"level 0, a hole at both ends", 0,
			[]rawEntry{rawHole(4096), rawLeaf(0x10, 4096), rawLeaf(0x30, 4096), rawLeaf(0x50, 4096), rawHole(1)},
			tree.Shape{Used: 12_288, Entries: 5, HoleFirst: true, HoleLast: true}},
		{"level 1, no hole at an end", 1,
			[]rawEntry{rawChild(0x10, 8192, 5000, 0x8002), rawHole(65_536), rawChild(0x30, 4096, 7, 0x0001)},
			tree.Shape{Used: 5007, Entries: 3}},
		{"level 1, begins with a hole", 1,
			[]rawEntry{
				rawHole(8192),
				rawChild(0x10, 8192, 4097, 0x0002),
				rawChild(0x30, 12_288, 8192, 0x0003),
				rawChild(0x50, 100, 100, 0x0001),
			},
			tree.Shape{Used: 12_389, Entries: 4, HoleFirst: true}},
		{"level 1, ends with a hole", 1,
			[]rawEntry{rawChild(0x10, 16_384, 4096, 0xc003), rawChild(0x30, 8192, 8192, 0x0002), rawHole(4096)},
			tree.Shape{Used: 12_288, Entries: 3, HoleLast: true}},
		{"level 1, a hole at both ends", 1,
			[]rawEntry{
				rawHole(4096),
				rawChild(0x10, 8192, 1, 0x4002),
				rawHole(8192),
				rawChild(0x30, 8192, 4096, 0x0002),
				rawHole(50),
			},
			tree.Shape{Used: 4097, Entries: 5, HoleFirst: true, HoleLast: true}},
	} {
		t.Run(tc.what, func(t *testing.T) {
			p := rawNode(byte(tc.level), tc.entries...)
			want := tree.Expect{Level: tc.level, Span: rawSpanOf(tc.entries), Last: true, Child: tc.shape}
			n := accepted(t, l, p, want)
			if got := n.Shape(); got != tc.shape {
				t.Errorf("Shape() = %+v, want %+v (ADR 0064 §1)", got, tc.shape)
			}

			for _, wrong := range []struct {
				what   string
				change func(*tree.Shape)
			}{
				{"Used one more", func(s *tree.Shape) { s.Used++ }},
				{"Used one less", func(s *tree.Shape) { s.Used-- }},
				{"Used of the whole span", func(s *tree.Shape) { s.Used = want.Span }},
				{"Entries one more", func(s *tree.Shape) { s.Entries++ }},
				{"Entries one less", func(s *tree.Shape) { s.Entries-- }},
				{"Entries 2048 more", func(s *tree.Shape) { s.Entries += 2048 }},
				{"Entries 65536 more", func(s *tree.Shape) { s.Entries += 65_536 }},
				{"the other HoleFirst", func(s *tree.Shape) { s.HoleFirst = !s.HoleFirst }},
				{"the other HoleLast", func(s *tree.Shape) { s.HoleLast = !s.HoleLast }},
				{"the zero Shape", func(s *tree.Shape) { *s = tree.Shape{} }},
			} {
				t.Run(wrong.what, func(t *testing.T) {
					lie := want
					wrong.change(&lie.Child)
					refused(t, l, p, lie, tree.RuleChild)

					lie.Top = true
					n := accepted(t, l, p, lie)
					if got := n.Shape(); got != tc.shape {
						t.Errorf("with Top true and a wrong Child, Shape() = %+v, want %+v (ADR 0064 §10)", got, tc.shape)
					}
				})
			}
		})
	}
}

// TestNoNodeHasOneEntryAndAHoleAtAnEnd covers ADR 0064, The test surface: no
// rule for the parent's entry judges a number of entries with ends that it
// cannot have, so RuleChild refuses every sound child of such an entry.
func TestNoNodeHasOneEntryAndAHoleAtAnEnd(t *testing.T) {
	l := dataLayout(t, 4096)
	for level, e := range []rawEntry{rawLeaf(0x10, 4096), rawChild(0x10, 4096, 4096, 1)} {
		p := rawNode(byte(level), e)
		want := tree.Expect{Level: level, Span: 4096, Last: true, Child: tree.Shape{Used: 4096, Entries: 1}}
		accepted(t, l, p, want)
		want.Child.HoleFirst = true
		refused(t, l, p, want, tree.RuleChild)
	}
}

// wantEntryPanics checks that n.Entry(i) panics.
func wantEntryPanics(t *testing.T, n tree.Node, i int) {
	t.Helper()
	defer func() {
		t.Helper()
		if recover() == nil {
			t.Errorf("Entry(%d) of a node of %d entries does not panic (ADR 0064 §10)", i, n.Len())
		}
	}()
	_ = n.Entry(i)
}

// TestEntryPanicsOutOfRange covers ADR 0064 §10 and The test surface: Entry
// panics outside 0 to Len()-1, and the zero Node has no entry at all.
func TestEntryPanicsOutOfRange(t *testing.T) {
	var zero tree.Node
	wantZeroNode(t, zero)
	wantEntryPanics(t, zero, 0)
	wantEntryPanics(t, zero, -1)

	l := dataLayout(t, 4096)
	for _, g := range goldens() {
		n := accepted(t, l, g.plaintext(), g.expect())
		wantEntryPanics(t, n, -1)
		wantEntryPanics(t, n, n.Len())
	}
}

// TestALeafHasTheZeroShape covers ADR 0064 §10: at level 0, Entry gives the
// zero Shape as Child.
func TestALeafHasTheZeroShape(t *testing.T) {
	l := dataLayout(t, 4096)
	p := rawNode(0, rawLeaf(0xf0, 4096), rawHole(4096), rawLeaf(0xf1, 4096))
	n := accepted(t, l, p, tree.Expect{Span: 12_288, Last: true, Top: true})
	for i, e := range entriesOf(n) {
		if e.Child != (tree.Shape{}) {
			t.Errorf("Entry(%d).Child of a node of level 0 = %+v, want the zero Shape (ADR 0064 §10)", i, e.Child)
		}
	}
}

// TestEntryHole covers ADR 0064 §10: Hole is true exactly for the zero name.
func TestEntryHole(t *testing.T) {
	for _, tc := range []struct {
		what string
		e    tree.Entry
		want bool
	}{
		{"the zero Entry", tree.Entry{}, true},
		{"the zero name with a span", tree.Entry{Span: 4096}, true},
		{"a name with only its first byte set", tree.Entry{Name: seal.Name{0: 1}}, false},
		{"a name with only its last byte set", tree.Entry{Name: seal.Name{31: 1}}, false},
		{"a whole name", leaf(0x10, 4096), false},
	} {
		if got := tc.e.Hole(); got != tc.want {
			t.Errorf("%s: Hole() = %v, want %v (ADR 0064 §10)", tc.what, got, tc.want)
		}
	}
}

// TestTwoDecodesOfOnePlaintext covers ADR 0064, The test surface: two calls at
// once are safe if nobody changes the input. It finds a write under -race.
func TestTwoDecodesOfOnePlaintext(t *testing.T) {
	l := dataLayout(t, 8192)
	entries := manyEntries(1, 100, oddHoles)
	p := rawNode(1, rawOf(entries)...)
	want := tree.Expect{Level: 1, Span: spanOf(entries), Last: true, Top: true}

	start := make(chan struct{})
	var wg sync.WaitGroup
	for range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			for range 20 {
				n, err := l.DecodeNode(p, want)
				if err != nil {
					t.Errorf("DecodeNode beside another one = %v, want nil (ADR 0064, The test surface)", err)
					return
				}
				if !slices.Equal(entriesOf(n), entries) {
					t.Errorf("DecodeNode beside another one gives other entries (ADR 0064, The test surface)")
				}
			}
		}()
	}
	close(start)
	wg.Wait()
}
