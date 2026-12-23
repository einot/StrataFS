package tree

// The seam of ADR 0064 §13: grid.encodeNode, and layouts with a small grid. The
// second table of The test surface says what follows the grid. This file is in
// package tree itself, because the seam is unexported. So every name that it
// declares begins with Test or gridTest.

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"testing"

	"strata/internal/seal"
)

// gridTestReal is the grid of every layout that strata makes (ADR 0064 §13).
var gridTestReal = grid{base: 1638, leafMax: 1638, upperMax: 1310, depthMax: 3}

// gridTestSmall are the small grids of ADR 0064 §13.
var gridTestSmall = []grid{
	{base: 3, leafMax: 3, upperMax: 3, depthMax: 16},
	{base: 4, leafMax: 4, upperMax: 3, depthMax: 16},
	{base: 8, leafMax: 8, upperMax: 8, depthMax: 16},
}

// gridTestEntries are n named entries of 4096 bytes for a node of level. Above
// level 0, each child has the number of entries that children says.
func gridTestEntries(level, n, children int) []Entry {
	entries := make([]Entry, n)
	for i := range entries {
		entries[i] = Entry{Name: seal.Name{0: byte(i), 1: byte(i >> 8), 31: 1}, Span: 4096}
		if level > 0 {
			entries[i].Child = Shape{Used: 4096, Entries: children}
		}
	}
	return entries
}

// gridTestRaw writes the node of gridTestEntries by ADR 0064 §1. It checks
// nothing, and does not use encodeNode.
func gridTestRaw(level, n, children int) []byte {
	b := []byte("SIND")
	b = append(b, 1, byte(level))
	b = binary.BigEndian.AppendUint16(b, uint16(n))
	b = append(b, make([]byte, 8)...)
	for _, e := range gridTestEntries(level, n, children) {
		b = append(b, e.Name[:]...)
		b = binary.BigEndian.AppendUint64(b, e.Span)
		if level > 0 {
			b = binary.BigEndian.AppendUint64(b, e.Child.Used)
			b = binary.BigEndian.AppendUint16(b, uint16(e.Child.Entries))
		}
	}
	return b
}

// gridTestLayout is a copy of DataLayout(4096) with the grid g.
func gridTestLayout(t *testing.T, g grid) Layout {
	t.Helper()
	l, err := DataLayout(4096)
	if err != nil {
		t.Fatalf("DataLayout(4096) = %v, want a layout (ADR 0064 §10)", err)
	}
	l.grid = g
	return l
}

// gridTestExpect is what DecodeNode is given for a top node of gridTestEntries.
func gridTestExpect(level, n int) Expect {
	return Expect{Level: level, Span: 4096 * uint64(n), Last: true, Top: true}
}

// gridTestAccepted checks that encodeNode of g and DecodeNode of a layout with
// g accept the node of gridTestEntries.
func gridTestAccepted(t *testing.T, g grid, level, n, children int) {
	t.Helper()
	raw := gridTestRaw(level, n, children)
	p, err := g.encodeNode(level, gridTestEntries(level, n, children))
	if err != nil || !bytes.Equal(p, raw) {
		t.Errorf("%+v.encodeNode of %d entries at level %d, with children of %d = %x, %v, want %x and nil (ADR 0064 §13, "+
			"The seam)", g, n, level, children, p, err, raw)
	}
	node, err := gridTestLayout(t, g).DecodeNode(raw, gridTestExpect(level, n))
	if err != nil || node.Len() != n {
		t.Errorf("with %+v, DecodeNode of %d entries at level %d, with children of %d, gives %d entries and %v, want them all "+
			"and nil (ADR 0064, P2 with a small grid)", g, n, level, children, node.Len(), err)
	}
}

// gridTestRefused checks that encodeNode of g gives ErrInvalid and nil for the
// node of gridTestEntries, and that DecodeNode of a layout with g refuses it by
// rule, or by ErrInvalid if rule is 0.
func gridTestRefused(t *testing.T, g grid, level, n, children int, rule Rule) {
	t.Helper()
	p, err := g.encodeNode(level, gridTestEntries(level, n, children))
	if err != ErrInvalid || p != nil {
		t.Errorf("%+v.encodeNode of %d entries at level %d, with children of %d = %x, %v, want nil and ErrInvalid (ADR 0064 "+
			"§13, The seam)", g, n, level, children, p, err)
	}
	node, err := gridTestLayout(t, g).DecodeNode(gridTestRaw(level, n, children), gridTestExpect(level, n))
	if rule == 0 {
		if err != ErrInvalid {
			t.Errorf("with %+v, DecodeNode at level %d = %v, want ErrInvalid (ADR 0064, P2 with a small grid)", g, level, err)
		}
	} else {
		gridTestWantRule(t, err, rule)
	}
	if node.Len() != 0 || node.Shape() != (Shape{}) {
		t.Errorf("with %+v, DecodeNode at level %d gives a Node of %d entries with its error, want the zero Node (ADR 0064, "+
			"The test surface)", g, level, node.Len())
	}
}

func gridTestWantRule(t *testing.T, err error, rule Rule) {
	t.Helper()
	var m *MalformedError
	if !errors.As(err, &m) || m == nil || m.Rule != rule {
		t.Errorf("the error is %v, want a *MalformedError with rule %v (ADR 0064, P2 with a small grid)", err, rule)
	}
}

// TestLayoutsHaveTheRealGrid covers ADR 0064 §13, The seam: both constructors
// set the field grid, and to the same numbers.
func TestLayoutsHaveTheRealGrid(t *testing.T) {
	data, err := DataLayout(4096)
	if err != nil {
		t.Fatalf("DataLayout(4096) = %v, want a layout (ADR 0064 §10)", err)
	}
	if data.grid != gridTestReal {
		t.Errorf("DataLayout(4096).grid = %+v, want %+v (ADR 0064 §13, The seam)", data.grid, gridTestReal)
	}
	if got := InodeFileLayout().grid; got != gridTestReal {
		t.Errorf("InodeFileLayout().grid = %+v, want %+v (ADR 0064 §13, The seam)", got, gridTestReal)
	}
}

// TestEncodeNodeIsThatOfTheRealGrid covers ADR 0064 §13, The seam: EncodeNode
// is encodeNode on the real grid, for what it accepts and what it refuses.
func TestEncodeNodeIsThatOfTheRealGrid(t *testing.T) {
	for _, tc := range []struct {
		level, n, children int
		ok                 bool
	}{
		{0, 1, 0, true},
		{0, 1638, 0, true},
		{0, 1639, 0, false},
		{0, 0, 0, false},
		{1, 3, 1638, true},
		{1, 1310, 1, true},
		{1, 1311, 1, false},
		{1, 3, 1639, false},
		{2, 3, 1310, true},
		{2, 1310, 1, true},
		{2, 1311, 1, false},
		{2, 3, 1311, false},
		{3, 1, 1, false},
		{-1, 1, 0, false},
	} {
		entries := gridTestEntries(tc.level, tc.n, tc.children)
		p, err := EncodeNode(tc.level, entries)
		q, errQ := gridTestReal.encodeNode(tc.level, entries)
		if !bytes.Equal(p, q) || (p == nil) != (q == nil) || err != errQ {
			t.Errorf("%d entries at level %d with children of %d: EncodeNode gives %d bytes and %v, and encodeNode of the real "+
				"grid %d bytes and %v, want the same (ADR 0064 §13, The seam)", tc.n, tc.level, tc.children, len(p), err, len(q), errQ)
		}
		if (err == nil) != tc.ok {
			t.Errorf("%d entries at level %d with children of %d: EncodeNode = %v, want it accepted: %v (ADR 0064 §10)", tc.n,
				tc.level, tc.children, err, tc.ok)
		}
	}
}

// TestSmallGridLevels covers ADR 0064, P2 with a small grid: the levels are 0
// to depthMax - 1.
func TestSmallGridLevels(t *testing.T) {
	for _, g := range gridTestSmall {
		for level := 0; level < 16; level++ {
			gridTestAccepted(t, g, level, 1, 1)
		}
		gridTestRefused(t, g, -1, 1, 1, 0)
		gridTestRefused(t, g, 16, 1, 1, 0)
	}
}

// TestSmallGridCounts covers ADR 0064, P2 with a small grid: a node has at most
// leafMax entries at level 0 and upperMax above. One more is RuleCount, since
// the node is still under 65,536 bytes.
func TestSmallGridCounts(t *testing.T) {
	for _, g := range gridTestSmall {
		for n := 1; n <= g.leafMax; n++ {
			gridTestAccepted(t, g, 0, n, 0)
		}
		gridTestRefused(t, g, 0, g.leafMax+1, 0, RuleCount)
		for _, level := range []int{1, 2, 15} {
			for n := 1; n <= g.upperMax; n++ {
				gridTestAccepted(t, g, level, n, 1)
			}
			gridTestRefused(t, g, level, g.upperMax+1, 1, RuleCount)
		}
	}
}

// TestSmallGridChildren covers ADR 0064, P2 with a small grid: a child has 1 to
// leafMax entries at level 1, and 1 to upperMax above level 1.
func TestSmallGridChildren(t *testing.T) {
	for _, g := range gridTestSmall {
		for _, tc := range []struct{ level, limit int }{
			{1, g.leafMax},
			{2, g.upperMax},
			{15, g.upperMax},
		} {
			for children := 1; children <= tc.limit; children++ {
				gridTestAccepted(t, g, tc.level, 2, children)
			}
			gridTestRefused(t, g, tc.level, 2, 0, RuleShape)
			gridTestRefused(t, g, tc.level, 2, tc.limit+1, RuleShape)
		}
	}
}

// TestBaseIsNotLookedAt covers ADR 0064, P2 with a small grid: nothing of P2
// looks at base. So a grid whose base is below leafMax has the limits of
// leafMax.
func TestBaseIsNotLookedAt(t *testing.T) {
	g := grid{base: 3, leafMax: 4, upperMax: 3, depthMax: 16}
	gridTestAccepted(t, g, 0, 4, 0)
	gridTestRefused(t, g, 0, 5, 0, RuleCount)
	gridTestAccepted(t, g, 1, 2, 4)
	gridTestRefused(t, g, 1, 2, 5, RuleShape)
}

// TestSmallGridRoots covers ADR 0064, P2 with a small grid: RuleRootDepth
// follows depthMax, and MaxSize and RuleRootSize do not follow the grid.
func TestSmallGridRoots(t *testing.T) {
	const maxSize uint64 = 1 << 43
	name := seal.Name{31: 1}
	for _, g := range gridTestSmall {
		t.Run(fmt.Sprintf("%+v", g), func(t *testing.T) {
			l := gridTestLayout(t, g)
			if err := l.CheckRoot(Root{Size: 8192, Used: 8192, Depth: 16, Name: name}); err != nil {
				t.Errorf("CheckRoot of a tree of depth 16 = %v, want nil (ADR 0064, P2 with a small grid)", err)
			}
			gridTestWantRule(t, l.CheckRoot(Root{Size: 8192, Used: 8192, Depth: 17, Name: name}), RuleRootDepth)

			if got := l.MaxSize(); got != maxSize {
				t.Errorf("MaxSize = %d, want 2^43 = %d: it does not follow the grid (ADR 0064 §13, The seam)", got, maxSize)
			}
			if err := l.CheckRoot(Root{Size: maxSize, Used: 1, Depth: 1, Name: name}); err != nil {
				t.Errorf("CheckRoot of a tree of 2^43 bytes = %v, want nil (ADR 0064, P2 with a small grid)", err)
			}
			gridTestWantRule(t, l.CheckRoot(Root{Size: maxSize + 1, Used: 1, Depth: 1, Name: name}), RuleRootSize)
		})
	}
}

// TestSettingTheGridOfACopy covers ADR 0064 §13, The seam: a Layout is a value,
// so the grid of a copy is not that of the original.
func TestSettingTheGridOfACopy(t *testing.T) {
	l := gridTestLayout(t, gridTestReal)
	small := l
	small.grid = gridTestSmall[0]
	if l.grid != gridTestReal {
		t.Errorf("after a change of a copy, the grid is %+v, want %+v (ADR 0064 §13, The seam)", l.grid, gridTestReal)
	}

	raw := gridTestRaw(0, 4, 0)
	if _, err := l.DecodeNode(raw, gridTestExpect(0, 4)); err != nil {
		t.Errorf("DecodeNode of 4 entries on the real grid = %v, want nil (ADR 0064 §8)", err)
	}
	_, err := small.DecodeNode(raw, gridTestExpect(0, 4))
	gridTestWantRule(t, err, RuleCount)

	deep := Root{Size: 8192, Used: 8192, Depth: 4, Name: seal.Name{31: 1}}
	gridTestWantRule(t, l.CheckRoot(deep), RuleRootDepth)
	if err := small.CheckRoot(deep); err != nil {
		t.Errorf("CheckRoot of a depth of 4 with a depthMax of 16 = %v, want nil (ADR 0064, P2 with a small grid)", err)
	}
}
