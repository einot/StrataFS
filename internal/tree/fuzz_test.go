package tree_test

// Test 6 of ADR 0064 §13: DecodeNode on hostile input, and what it allocates.

import (
	"bytes"
	"errors"
	"testing"

	"strata/internal/block"
	"strata/internal/tree"
)

// checkDecode checks what holds for every input of DecodeNode (ADR 0064 §8, §10
// and §13, test 6). A panic fails the test by itself.
func checkDecode(t *testing.T, l tree.Layout, plaintext []byte, want tree.Expect) {
	t.Helper()
	before := bytes.Clone(plaintext)
	n, err := l.DecodeNode(plaintext, want)
	if !bytes.Equal(plaintext, before) {
		t.Fatalf("DecodeNode changed the plaintext (ADR 0064, The test surface)")
	}

	invalid := want.Level < 0 || want.Level >= tree.MaxDepth || want.Span > maxSpan
	if invalid != (err == tree.ErrInvalid) {
		t.Fatalf("DecodeNode with %+v = %v, want ErrInvalid exactly for a level or a span out of range (ADR 0064 §10)",
			want, err)
	}
	if err != nil {
		wantZeroNode(t, n)
		if invalid {
			return
		}
		var m *tree.MalformedError
		if !errors.As(err, &m) || m == nil {
			t.Fatalf("DecodeNode = %v, want a *MalformedError (ADR 0064 §10)", err)
		}
		if m.Rule < tree.RuleLength || m.Rule > tree.RuleChild {
			t.Errorf("DecodeNode names the rule %v, want a rule of a node (ADR 0064 §8)", m.Rule)
		}
		if m.Ref != (block.Ref{}) {
			t.Errorf("DecodeNode gives the Ref %v, want the zero Ref (ADR 0064 §12)", m.Ref)
		}
		wantSort(t, err)
		wantVersion(t, err, plaintext)
		return
	}

	p, err := tree.EncodeNode(want.Level, entriesOf(n))
	if err != nil || !bytes.Equal(p, plaintext) {
		t.Fatalf("EncodeNode of an accepted node = %x, %v, want the same bytes %x: a node has one form (ADR 0064 §13, "+
			"test 6)", p, err, plaintext)
	}
	want.Top, want.Child = false, n.Shape()
	if _, err := l.DecodeNode(plaintext, want); err != nil {
		t.Fatalf("DecodeNode with the node's own Shape %+v as Child = %v, want nil (ADR 0064 §13, test 8)", want.Child, err)
	}
}

// FuzzDecodeNode covers test 6 of ADR 0064 §13.
func FuzzDecodeNode(f *testing.F) {
	add := func(p []byte, e tree.Expect, inodeFile bool) {
		f.Add(p, e.Level, e.Span, e.Last, e.Top, inodeFile, e.Child.Used, e.Child.Entries, e.Child.HoleFirst,
			e.Child.HoleLast)
	}
	for _, g := range goldens() {
		add(g.plaintext(), g.expect(), false)
		below := g.expect()
		below.Top, below.Child = false, g.shape
		add(g.plaintext(), below, false)
	}
	n1 := goldens()[0]
	add(n1.plaintext(), n1.expect(), true)
	for _, v := range []byte{0, 2, 255} {
		add(changed(n1.plaintext(), func(p []byte) { p[4] = v }), n1.expect(), false)
	}
	add(rawNode(0,
		rawLeaf(0x10, wrappingSpans[0]),
		rawHole(wrappingSpans[1]),
		rawLeaf(0x30, wrappingSpans[2]),
		rawLeaf(0x50, wrappingSpans[3]),
	), tree.Expect{Span: 8192, Last: true, Top: true}, false)
	add(nil, tree.Expect{Top: true}, false)
	add(rawNode(0), tree.Expect{Top: true}, false)
	add(rawNode(1, rawChild(0x10, 4096, 4096, 0x2001)), tree.Expect{Level: 1, Span: 4096, Last: true, Top: true}, false)
	add(n1.plaintext(), tree.Expect{Level: 3, Span: 1, Last: true, Top: true}, false)
	add(n1.plaintext(), tree.Expect{Span: maxSpan + 1, Last: true, Top: true}, false)

	data, err := tree.DataLayout(4096)
	if err != nil {
		f.Fatalf("DataLayout(4096) = %v, want a layout (ADR 0064 §10)", err)
	}
	f.Fuzz(func(t *testing.T, plaintext []byte, level int, span uint64, last, top, inodeFile bool, used uint64, entries int,
		holeFirst, holeLast bool) {
		l := data
		if inodeFile {
			l = tree.InodeFileLayout()
		}
		checkDecode(t, l, plaintext, tree.Expect{
			Level: level,
			Span:  span,
			Last:  last,
			Top:   top,
			Child: tree.Shape{Used: used, Entries: entries, HoleFirst: holeFirst, HoleLast: holeLast},
		})
	})
}

// TestEveryBitOfAGoldenNode is test 6 of ADR 0064 §13 without a fuzzer: each
// single bit of N1 to N4 is turned over, and what holds for every input holds.
func TestEveryBitOfAGoldenNode(t *testing.T) {
	l := dataLayout(t, 4096)
	for _, g := range goldens()[:4] {
		t.Run(g.name, func(t *testing.T) {
			p := g.plaintext()
			for bit := range 8 * len(p) {
				p[bit/8] ^= 1 << (bit % 8)
				checkDecode(t, l, p, g.expect())
				p[bit/8] ^= 1 << (bit % 8)
				if t.Failed() {
					t.Fatalf("%s with bit %d of byte %d turned over: see above", g.name, bit%8, bit/8)
				}
			}
			checkDecode(t, l, p, g.expect())
		})
	}
}

// The results of the measured calls are kept here, so that the compiler cannot
// remove a call, nor keep an allocation of its result on the stack.
var (
	allocNode tree.Node
	allocErr  error
)

// TestDecodeNodeAllocates covers ADR 0064, The test surface: DecodeNode
// allocates nothing for a node that it accepts, and at most the
// *MalformedError for one that it refuses. So no allocation grows with the
// input (ADR 0063 §5, rule 1).
func TestDecodeNodeAllocates(t *testing.T) {
	l := dataLayout(t, 8192)
	for _, tc := range []struct{ level, count int }{
		{0, 1},
		{0, tree.LeafEntries},
		{2, 1},
		{2, tree.UpperEntries},
	} {
		entries := rawOf(manyEntries(tc.level, tc.count, noHole))
		p, want := rawNode(byte(tc.level), entries...), topOf(tc.level, true, entries)
		allocs := testing.AllocsPerRun(100, func() { allocNode, allocErr = l.DecodeNode(p, want) })
		if allocErr != nil || allocNode.Len() != tc.count {
			t.Fatalf("DecodeNode of a sound node of level %d with %d entries gives %d entries and %v, want them all and nil "+
				"(ADR 0064 §8)", tc.level, tc.count, allocNode.Len(), allocErr)
		}
		if allocs != 0 {
			t.Errorf("DecodeNode allocates %v times for a sound node of level %d with %d entries, want 0: a Node is a view "+
				"(ADR 0064 §8)", allocs, tc.level, tc.count)
		}
	}

	leaves := rawOf(manyEntries(0, tree.LeafEntries, noHole))
	full, wantFull := rawNode(0, leaves...), topOf(0, true, leaves)
	nodes := rawOf(manyEntries(2, tree.UpperEntries, noHole))
	upper, wantUpper := rawNode(2, nodes...), topOf(2, true, nodes)
	for _, tc := range []struct {
		what string
		p    []byte
		want tree.Expect
		rule tree.Rule
	}{
		{"nil", nil, wantFull, tree.RuleLength},
		{"a wrong magic", changed(full, func(p []byte) { p[0] = 'X' }), wantFull, tree.RuleMagic},
		{"version 2", changed(full, func(p []byte) { p[4] = 2 }), wantFull, tree.RuleVersion},
		{"a full node of level 0 with a last span of 0", changed(full, func(p []byte) { clear(p[len(p)-8:]) }), wantFull,
			tree.RuleSpan},
		{"a full node of level 2 with a last used of 0", changed(upper, func(p []byte) { clear(p[len(p)-10 : len(p)-2]) }),
			wantUpper, tree.RuleShape},
	} {
		allocs := testing.AllocsPerRun(100, func() { allocNode, allocErr = l.DecodeNode(tc.p, tc.want) })
		wantRule(t, allocErr, tc.rule)
		wantZeroNode(t, allocNode)
		if allocs > 1 {
			t.Errorf("DecodeNode allocates %v times for %s, want at most 1, the *MalformedError (ADR 0064, The test surface)",
				allocs, tc.what)
		}
	}
}
