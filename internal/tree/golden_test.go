package tree_test

// Test 1 of ADR 0064 §13: the golden nodes N1 to N5, byte for byte.

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"slices"
	"strconv"
	"strings"
	"testing"

	"strata/internal/tree"
)

// goldenValues are the values of the nodes, as ADR 0064 §13 gives them. Two
// programs that share no code with strata computed them.
const goldenValues = `
N1.node 53494e44010000010000000000000000000102030405060708090a0b0c0d0e0f101112131415161718191a1b1c1d1e1f0000000000000001
N1.len 56
N2.node 53494e44010000030000000000000000202122232425262728292a2b2c2d2e2f303132333435363738393a3b3c3d3e3f000000000000100000000000000000000000000000000000000000000000000000000000000000000000000000002000404142434445464748494a4b4c4d4e4f505152535455565758595a5b5c5d5e5f0000000000000064
N2.len 136
N3.node 53494e440101000200000000000000000000000000000000000000000000000000000000000000000000000000000000000000000066600000000000000000000000606162636465666768696a6b6c6d6e6f707172737475767778797a7b7c7d7e7f000000000000100000000000000010000001
N3.len 116
N4.node 53494e44010100020000000000000000808182838485868788898a8b8c8d8e8f909192939495969798999a9b9c9d9e9f0000000000ccc0000000000000002000c004a0a1a2a3a4a5a6a7a8a9aaabacadaeafb0b1b2b3b4b5b6b7b8b9babbbcbdbebf000000000066600000000000006660000666
N4.len 116
N5.sha256 224d147e9b73b24f77ef8658de30f364dc1c71cfca17f9e6561c5f5d51a2d28e
N5.len 65516
`

// goldenValue is the value of key in goldenValues, or "".
func goldenValue(key string) string {
	for _, line := range strings.Split(goldenValues, "\n") {
		if k, v, ok := strings.Cut(line, " "); ok && k == key {
			return v
		}
	}
	return ""
}

// golden is one node of the first table of the golden vectors.
type golden struct {
	name    string
	level   int
	entries []tree.Entry
	span    uint64
	shape   tree.Shape
}

// expect is what DecodeNode is given for g: a top node, up to the end of the
// file.
func (g golden) expect() tree.Expect {
	return tree.Expect{Level: g.level, Span: g.span, Last: true, Top: true}
}

// plaintext is g by rawNode. TestGoldenNodes checks it against the values.
func (g golden) plaintext() []byte {
	return rawNode(byte(g.level), rawOf(g.entries)...)
}

func goldens() []golden {
	n5 := make([]tree.Entry, 1310)
	for i := range n5 {
		n5[i] = tree.Entry{
			Name:  hashName(i),
			Span:  6_870_269_952,
			Child: tree.Shape{Used: 6_870_269_952 - 4096*uint64(i), Entries: 1024},
		}
	}
	return []golden{
		{"N1", 0, []tree.Entry{leaf(0x00, 1)}, 1, tree.Shape{Used: 1, Entries: 1}},
		{"N2", 0, []tree.Entry{leaf(0x20, 4096), hole(8192), leaf(0x40, 100)}, 12_388,
			tree.Shape{Used: 4196, Entries: 3}},
		{"N3", 1, []tree.Entry{
			hole(6_709_248),
			child(0x60, 4096, tree.Shape{Used: 4096, Entries: 1}),
		}, 6_713_344, tree.Shape{Used: 4096, Entries: 2, HoleFirst: true}},
		{"N4", 1, []tree.Entry{
			child(0x80, 13_418_496, tree.Shape{Used: 8192, Entries: 4, HoleFirst: true, HoleLast: true}),
			child(0xa0, 6_709_248, tree.Shape{Used: 6_709_248, Entries: 1638}),
		}, 20_127_744, tree.Shape{Used: 6_717_440, Entries: 2}},
		{"N5", 2, n5, 9_000_053_637_120, tree.Shape{Used: 8_996_541_747_200, Entries: 1310}},
	}
}

// checkGolden compares p with the values of g. from says what made p.
func checkGolden(t *testing.T, g golden, from string, p []byte) {
	t.Helper()
	if got, want := strconv.Itoa(len(p)), goldenValue(g.name+".len"); got != want {
		t.Errorf("%s of %s has %s bytes, want %s (ADR 0064 §13, the golden vectors)", from, g.name, got, want)
	}
	if want := goldenValue(g.name + ".node"); want != "" {
		if got := hex.EncodeToString(p); got != want {
			t.Errorf("%s of %s =\n%s, want\n%s (ADR 0064 §13, the golden vectors)", from, g.name, got, want)
		}
		return
	}
	sum := sha256.Sum256(p)
	if got, want := hex.EncodeToString(sum[:]), goldenValue(g.name+".sha256"); got != want {
		t.Errorf("SHA-256 of %s of %s = %s, want %s (ADR 0064 §13, the golden vectors)", from, g.name, got, want)
	}
}

// TestGoldenNodes covers test 1 of ADR 0064 §13: EncodeNode gives exactly the
// golden bytes, and DecodeNode gives back what they were made from. The tests'
// own rawNode is held to the same bytes.
func TestGoldenNodes(t *testing.T) {
	l := dataLayout(t, 4096)
	for _, g := range goldens() {
		t.Run(g.name, func(t *testing.T) {
			checkGolden(t, g, "the tests' rawNode", g.plaintext())

			p, err := tree.EncodeNode(g.level, g.entries)
			if err != nil {
				t.Fatalf("EncodeNode of %s = %v, want nil (ADR 0064 §13)", g.name, err)
			}
			checkGolden(t, g, "EncodeNode", p)

			before := bytes.Clone(p)
			n := accepted(t, l, p, g.expect())
			if n.Len() != len(g.entries) {
				t.Errorf("%s: Len() = %d, want %d (ADR 0064 §10)", g.name, n.Len(), len(g.entries))
			}
			if got := n.Shape(); got != g.shape {
				t.Errorf("%s: Shape() = %+v, want %+v (ADR 0064 §1)", g.name, got, g.shape)
			}
			if !slices.Equal(entriesOf(n), g.entries) {
				t.Errorf("%s: the decoded entries are not the encoded ones (ADR 0064 §13, test 1)", g.name)
			}
			if !bytes.Equal(p, before) {
				t.Errorf("%s: DecodeNode changed the plaintext (ADR 0064, The test surface)", g.name)
			}
		})
	}
}
