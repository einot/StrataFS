package tree

// The golden roots T1 to T11 of ADR 0064 §13, and the depths of test 32 on the real
// grid. Each file is one Splice from the zero Root.

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"
	"testing"

	"strata/internal/block"
	"strata/internal/seal"
)

// gridTestGolden is the text block of The values of the roots in ADR 0064 §13.
const gridTestGolden = `
T1.root 0000000000000000000000000000000000000000000000000000000000000000
T1.inline 000102030405060708090a0b0c0d0e0f101112131415161718191a1b1c1d1e1f202122232425262728292a2b2c2d2e2f303132333435363738393a3b3c3d3e3f404142434445464748494a4b4c4d4e4f505152535455565758595a5b5c5d5e5f606162636465666768696a6b6c6d6e6f707172737475767778797a7b7c7d7e7f808182838485868788898a8b8c8d8e8f90919293
T2.root 7834d0515667e46923f3a6c054268e06bc2301491b8eda225d1f4317918206fe
T2.block.0 data 7834d0515667e46923f3a6c054268e06bc2301491b8eda225d1f4317918206fe
T3.root ffc3cf917bd433a37d273a3527bc010800dd58d59000f8c3cadf61bd5bac5f27
T3.block.0 data d67c656e01756650d77717b0839985a056ec28ffe174601d690fc407a2ceffca
T3.block.1 data 5c62e091b8c0565f1bafad0dad5934276143ae2ccef7a5381e8ada5b1a8d26d2
T3.block.2 indirect ffc3cf917bd433a37d273a3527bc010800dd58d59000f8c3cadf61bd5bac5f27
T4.root c620e1069b0b613b4d6d4d1ebaced01e271907540d418bb09e4fbd5ce23e7197
T4.block.0 data d67c656e01756650d77717b0839985a056ec28ffe174601d690fc407a2ceffca
T4.block.1 indirect c620e1069b0b613b4d6d4d1ebaced01e271907540d418bb09e4fbd5ce23e7197
T5.root 70577f5eefcdcfbfe32b7358a97f0950c5bf60ec81e46ac32487d523f4c2fc94
T5.block.0 data d67c656e01756650d77717b0839985a056ec28ffe174601d690fc407a2ceffca
T5.block.1 indirect 70577f5eefcdcfbfe32b7358a97f0950c5bf60ec81e46ac32487d523f4c2fc94
T6.root 0000000000000000000000000000000000000000000000000000000000000000
T7.root 284e7858fad93f08973820687ac2e86f1f7069b9c459463ae9bea95c72d2718d
T7.block.0 data f0c500e2401e1aee33d11ae25ae14e574820fbdb1731670af1888f88f3c17794
T7.block.1 indirect 284e7858fad93f08973820687ac2e86f1f7069b9c459463ae9bea95c72d2718d
T8.root 1d26ed394da9398c2545bf7f3a2e79bd30d7121baea594e47e4309c91414ec10
T8.block.0 data c0af4812a17b255cb8ff346e08af5202427c78d9fb4fbd477c9b006d0d53242d
T8.block.1 data 589a37f9d26a6b44c686803433d0ff2a6bf867e7ecc29d27c5ad35b8f9b7d295
T8.block.2 indirect 1d26ed394da9398c2545bf7f3a2e79bd30d7121baea594e47e4309c91414ec10
T9.root e1c1be958412ddb7c6b0eacdcdf5aa886d0e250c52907076dea024ef1928c01f
T9.block.0 data d67c656e01756650d77717b0839985a056ec28ffe174601d690fc407a2ceffca
T9.block.1 indirect 204739debdcaeb63ba5d604b616d8b5580beba4fb1216474d5e1b60c81af303b
T9.block.2 indirect ad1d4efc82c2a4f8aacd0472655386f4fb94e2bb81e92f3ce04db548ec7d9649
T9.block.3 indirect e1c1be958412ddb7c6b0eacdcdf5aa886d0e250c52907076dea024ef1928c01f
T10.root 2aa734c31e0022ff74298c13b5eee892b8ecc0dd8bd415b682788ba59af5aa4d
T10.block.0 data d67c656e01756650d77717b0839985a056ec28ffe174601d690fc407a2ceffca
T10.block.1 indirect 204739debdcaeb63ba5d604b616d8b5580beba4fb1216474d5e1b60c81af303b
T10.block.2 indirect 3b07ce3a931aaaff99d14fbefaa4c7451e77ec08a037e29cd9f6a9f77c9dbe85
T10.block.3 indirect 2aa734c31e0022ff74298c13b5eee892b8ecc0dd8bd415b682788ba59af5aa4d
T11.root 1c3dc3bafbcbac73cca518ac08aa724504cd051319faffd358499b9b6d57665f
T11.block.0 data d67c656e01756650d77717b0839985a056ec28ffe174601d690fc407a2ceffca
T11.block.1 indirect 204739debdcaeb63ba5d604b616d8b5580beba4fb1216474d5e1b60c81af303b
T11.block.2 indirect ad1d4efc82c2a4f8aacd0472655386f4fb94e2bb81e92f3ce04db548ec7d9649
T11.block.3 indirect b537c095e1d6dee7864a7aa8a9932868fdde4c1a4abe620c0b176cda324594fb
T11.block.4 indirect 17ab63934ea9f903b0883eba9ef8ead938a0d08a0b6ab4178874419734d0f5b0
T11.block.5 indirect 1c3dc3bafbcbac73cca518ac08aa724504cd051319faffd358499b9b6d57665f
`

// The name keys of ADR 0062 §14, G1. They are public test values.
const (
	gridTestDataKey     = "cb11f37abb4bdbdff4a5e0a22baf31c30e7f25ed0e15d9501263c2e9d635564e"
	gridTestIndirectKey = "2305cd21ed5545b7c38ddb2d826ed519247b41d03aee33c5a792dd670510f31b"
)

// gridTestValues are the lines of gridTestGolden for the file name: the values of
// its root and its inline bytes, and its blocks as "kind name", in their order.
func gridTestValues(t *testing.T, name string) (root, inline string, blocks []string) {
	t.Helper()
	for _, line := range strings.Split(strings.TrimSpace(gridTestGolden), "\n") {
		key, value, _ := strings.Cut(line, " ")
		switch {
		case key == name+".root":
			root = value
		case key == name+".inline":
			inline = value
		case strings.HasPrefix(key, name+".block."):
			if want := fmt.Sprintf("%s.block.%d", name, len(blocks)); key != want {
				t.Fatalf("the line %s comes where %s must be (ADR 0064 §13, The values of the roots)", key, want)
			}
			blocks = append(blocks, value)
		}
	}
	if root == "" {
		t.Fatalf("there is no value of the root of %s (ADR 0064 §13, The values of the roots)", name)
	}
	return root, inline, blocks
}

// gridTestKindText is the name of a kind in gridTestGolden.
func gridTestKindText(k seal.Kind) string {
	switch k {
	case seal.KindData:
		return "data"
	case seal.KindIndirect:
		return "indirect"
	}
	return fmt.Sprint(k)
}

// gridTestAsGolden checks a result against the row of the table of the roots in ADR
// 0064 §13, and against its values.
func gridTestAsGolden(t *testing.T, name string, got Root, list []Block, size, used uint64, depth uint32) {
	t.Helper()
	root, inline, blocks := gridTestValues(t, name)
	if got.Size != size || got.Used != used || got.Depth != depth {
		t.Errorf("%s: Size, Used and Depth are %d, %d and %d, want %d, %d and %d (ADR 0064 §13)", name, got.Size, got.Used, got.Depth, size,
			used, depth)
	}
	if text := hex.EncodeToString(got.Name[:]); text != root {
		t.Errorf("%s: the name of the root is %s, want %s (ADR 0064 §13, The values of the roots)", name, text, root)
	}
	want := inline + strings.Repeat("00", InlineSize-len(inline)/2)
	if text := hex.EncodeToString(got.Inline[:]); text != want {
		t.Errorf("%s: the inline bytes are %s, want %s (ADR 0064 §13, The values of the roots)", name, text, want)
	}
	if len(list) != len(blocks) {
		t.Errorf("%s: the list has %d blocks, want %d (ADR 0064 §13, The values of the roots)", name, len(list), len(blocks))
	}
	for i := range min(len(list), len(blocks)) {
		ref := list[i].Ref
		if text := gridTestKindText(ref.Kind) + " " + hex.EncodeToString(ref.Name[:]); text != blocks[i] {
			t.Errorf("%s: block %d is %s, want %s (ADR 0064 §13, The values of the roots)", name, i, text, blocks[i])
		}
	}
}

// gridTestEach is one chunk with the bytes p for each slot from first to end - 1.
func gridTestEach(p []byte, first, end uint64) []Chunk {
	chunks := make([]Chunk, 0, end-first)
	for i := first; i < end; i++ {
		chunks = append(chunks, Chunk{Index: i, Data: p})
	}
	return chunks
}

// gridTestSealed is what the sealer of ADR 0062 §14 names: HMAC-SHA-256 of the
// plaintext with the name key of the kind.
func gridTestSealed(t *testing.T) gridTestNaming {
	t.Helper()
	keys := make(map[seal.Kind][]byte)
	for kind, text := range map[seal.Kind]string{seal.KindData: gridTestDataKey, seal.KindIndirect: gridTestIndirectKey} {
		key, err := hex.DecodeString(text)
		if err != nil {
			t.Fatal(err)
		}
		keys[kind] = key
	}
	return func(k seal.Kind, plaintext []byte) (block.Ref, error) {
		key, ok := keys[k]
		if !ok {
			return block.Ref{}, fmt.Errorf("the test has no name key for the kind %v", k)
		}
		mac := hmac.New(sha256.New, key)
		mac.Write(plaintext)
		return block.Ref{Kind: k, Name: seal.Name(mac.Sum(nil))}, nil
	}
}

// TestSpliceGolden covers ADR 0064 §13, The golden vectors: T1 to T10. Check accepts
// each of them.
func TestSpliceGolden(t *testing.T) {
	const slot = 4096
	c := gridTestDataCut(t, slot, gridTestReal)
	pat := gridTestPat(slot)
	long := gridTestPat(slot + 1)
	one := make([]byte, slot)
	one[0] = 1
	t3 := []Chunk{{0, long[:slot]}, {1, long[slot:]}}
	for _, tc := range []struct {
		name   string
		size   uint64
		used   uint64
		depth  uint32
		chunks []Chunk
	}{
		{"T1", 148, 148, 0, []Chunk{{0, gridTestPat(148)}}},
		{"T2", 149, 149, 0, []Chunk{{0, gridTestPat(149)}}},
		{"T3", 4097, 4097, 1, t3},
		{"T4", 12288, 8192, 1, []Chunk{{0, pat}, {2, pat}}},
		{"T5", 6713344, 4096, 1, []Chunk{{1638, pat}}},
		{"T6", 1 << 40, 0, 0, nil},
		{"T7", 10989748225, 4096, 1, []Chunk{{0, one}}},
		{"T8", 4097, 4097, 1, t3},
		{"T9", 6713344, 6713344, 2, gridTestEach(pat, 0, 1639)},
		{"T10", 26836992, 6713344, 2, append(gridTestEach(pat, 0, 1638), Chunk{6551, pat})},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := gridTestNewBlocks(t)
			if tc.name == "T8" {
				b.onName(gridTestSealed(t))
			}
			trees := gridTestTrees(t, c, b)
			e := Edit{Size: tc.size, Chunks: tc.chunks}
			o := gridTestSplice(t, context.Background(), b, trees, Root{}, e)
			if o.gridTestOutcome != gridTestAccept || len(o.log) != 0 {
				t.Fatalf("Splice %s with %v after %d fetches, want nil without a fetch (ADR 0064 §6)", o.end, o.err, len(o.log))
			}
			gridTestAsGolden(t, tc.name, o.root, o.list, tc.size, tc.used, tc.depth)
			for i, l := range o.list {
				if ref, err := b.Name(l.Ref.Kind, l.Plaintext); err != nil || ref != l.Ref {
					t.Errorf("block %d of the list is %v, and its plaintext has the name %v, %v (ADR 0064 §6)", i, l.Ref, ref, err)
				}
			}
			if err := trees.Check(context.Background(), Root{}, e, o.root, o.list); err != nil {
				t.Errorf("Check of the result = %v, want nil (ADR 0064 §13, test 40)", err)
			}
		})
	}
}

// gridTestOneSlice is a Blocks for files whose chunks are all one slice. It names
// that slice once, and tells it by its address.
type gridTestOneSlice struct {
	t     *testing.T
	chunk []byte
	ref   block.Ref
}

func (b *gridTestOneSlice) Name(k seal.Kind, plaintext []byte) (block.Ref, error) {
	if k == b.ref.Kind && len(plaintext) == len(b.chunk) && &plaintext[0] == &b.chunk[0] {
		return b.ref, nil
	}
	if k != seal.KindIndirect {
		b.t.Errorf("Splice names a block of kind %v that is not the chunk of the caller (ADR 0064 §6)", k)
	}
	return gridTestRef(k, plaintext), nil
}

func (b *gridTestOneSlice) Fetch(_ context.Context, r block.Ref) ([]byte, error) {
	b.t.Errorf("Splice fetches %v with Keep 0, want no fetch (ADR 0064 §6)", r)
	return nil, &block.Error{Op: "fetch", Ref: r, Err: fmt.Errorf("%w: gone", block.ErrMissing)}
}

// TestSpliceDepthsOfTheRealGrid covers ADR 0064 §13, test 32 and T11: files of one
// repeated chunk at the limits of a depth. T9 is the one of 1,639 slots.
func TestSpliceDepthsOfTheRealGrid(t *testing.T) {
	const slot = 4096
	c := gridTestDataCut(t, slot, gridTestReal)
	pat := gridTestPat(slot)
	b := &gridTestOneSlice{t: t, chunk: pat, ref: gridTestRef(seal.KindData, pat)}
	trees := gridTestTrees(t, c, b)
	chunks := gridTestEach(pat, 0, 2145781)
	for _, tc := range []struct {
		slots uint64
		depth uint32

		// list is the number of different blocks.
		list int
	}{
		{1638, 1, 2},
		{2145780, 2, 3},
		{2145781, 3, 6},
	} {
		size := tc.slots * slot
		root, list, err := trees.Splice(context.Background(), Root{}, Edit{Size: size, Chunks: chunks[:tc.slots]})
		if err != nil {
			t.Fatalf("%d slots: Splice = %v, want nil (ADR 0064 §13, test 32)", tc.slots, err)
		}
		if root.Size != size || root.Used != size || root.Depth != tc.depth || len(list) != tc.list {
			t.Errorf("%d slots: Size, Used and Depth are %d, %d and %d with %d blocks, want %d, %d and %d with %d (ADR 0064 §13, test 32)",
				tc.slots, root.Size, root.Used, root.Depth, len(list), size, size, tc.depth, tc.list)
		}
		if tc.slots == 2145781 {
			gridTestAsGolden(t, "T11", root, list, 8789118976, 8789118976, 3)
		}
	}
}
