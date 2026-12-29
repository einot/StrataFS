package inspect_test

import (
	"bytes"
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"

	"strata/internal/dir"
	"strata/internal/inode"
	"strata/internal/inspect"
	"strata/internal/seal"
	"strata/internal/tree"
	"strata/internal/vfs"
)

// metadata is a kind of block of metadata in the filesystem of buildRich, or of buildDeep.
type metadata struct {
	name string

	// build makes the filesystem.
	build func(*stock)
	place func(*view) place

	// path is that of the object, or empty for the inode file. step is the first one that reads the block.
	path string
	step inspect.Step

	// isCounted says that the counts are judged without the block.
	isCounted bool
}

// buildDeep is buildRich, and the inode file has a node for each block.
func buildDeep(s *stock) {
	buildRich(s)
	s.reshape = s.deepen(-1)
}

// inodeNode is the node above the block of the inode file with this index, in the tree of deepen.
func inodeNode(v *view, index int) place {
	nodes, _ := v.inodeFile()
	return at(v.t, "a node of the inode file below the top node", nodes, 1+index)
}

var kindsOfMetadata = []metadata{
	{"a node of a file", buildRich, func(v *view) place { return v.node(richChunks) }, "/chunks", inspect.StepFiles, true},
	{"a leaf of a small directory", buildRich, func(v *view) place { return v.leaf(richSub, 0) }, "/sub", inspect.StepNames, false},
	{"a leaf of a large directory", buildRich, func(v *view) place { return v.leaf(richBig, 1) }, "/big", inspect.StepNames, false},
	{"a node of a directory", buildRich, func(v *view) place { return v.dirNode(richBig) }, "/big", inspect.StepNames, false},
	{"a block of the inode file", buildRich, func(v *view) place { return v.inodeBlock(1) }, "", inspect.StepRecords, false},
	{"a node of the inode file", buildDeep, func(v *view) place { return inodeNode(v, 1) }, "", inspect.StepRecords, false},
}

// TestMissingAndDamagedBlocks is the part of test 2 of ADR 0070 §11 for blocks that are gone or changed, for each
// kind of block.
func TestMissingAndDamagedBlocks(t *testing.T) {
	t.Parallel()
	for _, secret := range [][]byte{nil, secretOf(1)} {
		for _, kind := range []inspect.Kind{inspect.KindMissing, inspect.KindDamaged} {
			change := damaged
			if kind == inspect.KindMissing {
				change = func([]byte) []byte { return nil }
			}
			mode := fmt.Sprintf("encrypted %v, %s, ", secret != nil, kind)
			for _, m := range kindsOfMetadata {
				parallel(t, mode+m.name, func(t *testing.T) {
					b := newBucket(t, secret, seal.CompressionNone)
					b.edit(m.build)
					epoch, p := b.epoch(), m.place(b.view())
					b.change(p.key(), change)
					want := []inspect.Finding{p.finding(kind, epoch, nil)}
					if m.path != "" {
						want = append(want, pathOf(p.inode, m.path))
					}
					for _, contents := range []bool{false, true} {
						what := fmt.Sprintf("Contents %v", contents)
						out := b.check(inspect.CheckOptions{Contents: contents})
						out.wantErr(t, what, inspect.ErrIncomplete)
						out.wantFindings(t, what, want...)
						out.wantCounted(t, what, m.isCounted)
						out.wantAllPaths(t, what, true)
					}
				})
			}
			for _, c := range []struct {
				name  string
				n     inode.Number
				index int
				path  string
			}{
				{"a chunk of a file with a node", richChunks, 1, "/chunks"},
				{"a chunk after a hole", richHoles, 1, "/holes"},
				{"the chunk of a symlink", richTarget, 0, "/long-link"},
				{"a stored chunk of zeros", richZeros, 0, "/zeros"},
			} {
				parallel(t, mode+c.name, func(t *testing.T) {
					b := newBucket(t, secret, seal.CompressionNone)
					b.edit(buildRich)
					epoch, p := b.epoch(), b.view().chunk(c.n, c.index)
					b.change(p.key(), change)
					for _, contents := range []bool{false, true} {
						what := fmt.Sprintf("Contents %v", contents)
						out := b.check(inspect.CheckOptions{Contents: contents})
						out.wantErr(t, what, nil)
						out.wantCounted(t, what, true)
						if kind == inspect.KindDamaged && !contents {
							// The bytes of a chunk are not looked at.
							out.wantFindings(t, what)
							continue
						}
						out.wantFindings(t, what, p.finding(kind, epoch, nil), pathOf(c.n, c.path))
						out.wantAllPaths(t, what, true)
					}
				})
			}
		}
	}
}

// TestDamageInASharedTree is the part of test 2 of ADR 0070 §11 for a chunk that two files name: each has its line.
func TestDamageInASharedTree(t *testing.T) {
	t.Parallel()
	b := plainBucket(t, func(s *stock) {
		shared := s.tree(content(1, 5000))
		s.putFile(2, shared, 1)
		s.putFile(3, shared, 1)
		s.root(file("one", 2), file("two", 3))
	})
	epoch, v := b.epoch(), b.view()
	for _, c := range []struct {
		name     string
		one, two place
		err      error
	}{
		{"a chunk", v.chunk(2, 1), v.chunk(3, 1), nil},
		{"a node", v.node(2), v.node(3), inspect.ErrIncomplete},
	} {
		repair := b.lose(c.one.key())
		for _, contents := range []bool{false, true} {
			out := b.check(inspect.CheckOptions{Contents: contents})
			out.wantErr(t, c.name, c.err)
			out.wantFindings(t, c.name, c.one.finding(inspect.KindMissing, epoch, nil), c.two.finding(inspect.KindMissing, epoch, nil),
				pathOf(2, "/one"), pathOf(3, "/two"))
		}
		repair()
	}
}

// TestMalformedBlocks is the part of test 2 of ADR 0070 §11 for blocks that break a rule of ADR 0064 or ADR 0066.
func TestMalformedBlocks(t *testing.T) {
	t.Parallel()
	const n inode.Number = 20
	for _, m := range malformedMetadata {
		parallel(t, m.name, func(t *testing.T) {
			b := plainBucket(t, m.build)
			epoch, p := b.epoch(), m.place(b.view())
			want := []inspect.Finding{p.finding(inspect.KindMalformed, epoch, m.err)}
			if m.path != "" {
				want = append(want, pathOf(p.inode, m.path))
			}
			for _, contents := range []bool{false, true} {
				what := fmt.Sprintf("Contents %v", contents)
				out := b.check(inspect.CheckOptions{Contents: contents})
				out.wantErr(t, what, inspect.ErrIncomplete)
				out.wantFindings(t, what, want...)
				out.wantCounted(t, what, m.isCounted)
			}
		})
	}

	parallel(t, "used in the record of a file", func(t *testing.T) {
		b := plainBucket(t, func(s *stock) {
			root := s.tree(slices.Concat(content(1, chunkSize), make([]byte, 2*chunkSize), content(2, 100)))
			root.Used++
			s.putFile(n, root, 1)
			s.root(file("used", n))
		})
		out := b.check(inspect.CheckOptions{})
		// It hides nothing, so the run is complete.
		out.wantErr(t, "RuleRootUsed", nil)
		out.wantCounted(t, "RuleRootUsed", true)
		out.wantFindings(t, "RuleRootUsed", inspect.Finding{Kind: inspect.KindMalformed, Epoch: b.epoch(), Inode: n,
			Err: rule{tree: tree.RuleRootUsed}}, pathOf(n, "/used"))
	})

	for _, first := range []inode.Number{n, n + 1} {
		parallel(t, fmt.Sprintf("a chunk with the wrong length in the file %d", first), func(t *testing.T) {
			// Both files name one chunk of 200 bytes, and one of them says that it has 300.
			b := plainBucket(t, func(s *stock) {
				right := s.tree(content(1, 200))
				wrong := right
				wrong.Size, wrong.Used = 300, 300
				s.putFile(n, right, 1)
				s.putFile(n+1, right, 1)
				s.putFile(first, wrong, 1)
				s.root(file("a", n), file("b", n+1))
			})
			epoch, p := b.epoch(), b.view().chunk(first, 0)
			path := map[inode.Number]string{n: "/a", n + 1: "/b"}[first]
			// With one worker, the file with the lower number is surely read first.
			for _, workers := range []int{1, 0, 0} {
				out := b.check(inspect.CheckOptions{Contents: true, Workers: workers})
				out.wantErr(t, "with Contents", nil)
				out.wantFindings(t, "with Contents", p.finding(inspect.KindMalformed, epoch, rule{tree: tree.RuleLeaf}), pathOf(first, path))
			}
			out := b.check(inspect.CheckOptions{})
			out.wantErr(t, "without Contents", nil)
			out.wantFindings(t, "without Contents")
		})
	}
}

// malformed is a kind of metadata with the error of its line.
type malformed struct {
	metadata
	err error
}

// buildMalformed makes a sound filesystem with one malformed directory or file, which make gives a record.
func buildMalformed(name string, t vfs.FileType, make func(s *stock, n inode.Number)) func(*stock) {
	return func(s *stock) {
		s.t.Helper()
		make(s, 20)
		s.root(entry(name, 20, t))
	}
}

// offReserved is the first reserved byte in the head of each block (ADR 0064 §2, ADR 0066 §2).
const offReserved = 8

var malformedMetadata = []malformed{
	{metadata{"a node of a file", buildMalformed("file", vfs.TypeReg, func(s *stock, n inode.Number) {
		root := s.tree(content(1, 5000))
		root.Name = s.patchBlock(seal.KindIndirect, root.Name, offReserved, 1)
		s.putFile(n, root, 1)
	}), func(v *view) place {
		r := v.record(20)
		return place{20, refOf(seal.KindIndirect, r.Tree.Name), 0, r.Tree.Size}
	}, "/file", inspect.StepFiles, true}, rule{tree: tree.RuleReserved}},

	{metadata{"a leaf of a directory", buildMalformed("dir", vfs.TypeDir, func(s *stock, n inode.Number) {
		s.putFile(30, tree.Root{}, 1)
		root := s.names(file(longName(1), 30))
		root.Name = s.patchBlock(seal.KindDirent, root.Name, offReserved, 1)
		s.putDir(n, inode.Root, root, 0)
	}), func(v *view) place {
		return place{inode: 20, ref: refOf(seal.KindDirent, v.record(20).Dir.Name)}
	}, "/dir", inspect.StepNames, false}, rule{dir: dir.RuleReserved}},

	{metadata{"one name twice in a directory", buildMalformed("dir", vfs.TypeDir, func(s *stock, n inode.Number) {
		s.putFile(30, tree.Root{}, 2)
		one := file(longName(1), 30)
		one.Cookie = s.sealer.DirHash(one.Name) << 7
		two := one
		two.Cookie++
		s.putDir(n, inode.Root, s.rawLeaf(one, two), 0)
	}), func(v *view) place {
		return place{inode: 20, ref: refOf(seal.KindDirent, v.record(20).Dir.Name)}
	}, "/dir", inspect.StepNames, false}, rule{dir: dir.RuleDuplicate}},

	{metadata{"a node of a directory", buildMalformed("dir", vfs.TypeDir, func(s *stock, n inode.Number) {
		var many []dir.Entry
		for i := range bigNames {
			many = append(many, file(longName(i), 30))
		}
		s.putFile(30, tree.Root{}, bigNames)
		root := s.names(many...)
		root.Name = s.patchBlock(seal.KindIndirect, root.Name, offReserved, 1)
		s.putDir(n, inode.Root, root, 0)
	}), func(v *view) place {
		return place{inode: 20, ref: refOf(seal.KindIndirect, v.record(20).Dir.Name)}
	}, "/dir", inspect.StepNames, false}, rule{dir: dir.RuleReserved}},

	{metadata{"an inline directory", buildMalformed("dir", vfs.TypeDir, func(s *stock, n inode.Number) {
		s.putFile(30, tree.Root{}, 1)
		one := file("name", 30)
		one.Cookie = s.sealer.DirHash("another name") << 7
		root := dir.Root{Size: uint64(one.Size()), Count: 1}
		copy(root.Inline[:], rawEntry(one))
		s.putDir(n, inode.Root, root, 0)
	}), func(*view) place { return place{inode: 20} }, "/dir", inspect.StepNames, false}, rule{dir: dir.RuleHash}},

	{metadata{"a block of the inode file", func(s *stock) {
		buildRich(s)
		s.reshape = s.cutInodeBlock(1)
	}, func(v *view) place { return v.inodeBlock(1) }, "", inspect.StepRecords, false}, rule{tree: tree.RuleLeaf}},

	{metadata{"a node of the inode file", func(s *stock) {
		buildRich(s)
		s.reshape = s.deepen(1)
	}, func(v *view) place { return v.topEntry(1) }, "", inspect.StepRecords, false}, rule{tree: tree.RuleChild}},
}

// TestRecordFindings covers a damaged record, for test 2 of ADR 0070 §11, and record 0, for test 3.
func TestRecordFindings(t *testing.T) {
	t.Parallel()
	b := plainBucket(t, func(s *stock) {
		buildRich(s)
		s.patchRecord(richEmpty, func(raw []byte) { raw[9] = 9 })
	})
	out := b.check(inspect.CheckOptions{})
	out.wantErr(t, "a damaged record", inspect.ErrIncomplete)
	out.wantCounted(t, "a damaged record", false)
	// The name of the object gives no line of its own.
	out.wantFindings(t, "a damaged record", inspect.Finding{Kind: inspect.KindRecord, Epoch: b.epoch(), Inode: richEmpty,
		Err: rule{record: inode.RuleType}}, pathOf(richEmpty, "/empty"))

	b = plainBucket(t, func(s *stock) {
		buildRich(s)
		s.patchRecord(0, func(raw []byte) { raw[0] = 1 })
	})
	out = b.check(inspect.CheckOptions{})
	out.wantErr(t, "record 0", inspect.ErrIncomplete)
	out.wantCounted(t, "record 0", false)
	// No name leads to record 0, and no path is missing.
	out.wantFindings(t, "record 0", inspect.Finding{Kind: inspect.KindRecord, Epoch: b.epoch(), Err: rule{record: inode.RuleZero}})
	out.wantAllPaths(t, "record 0", true)
}

// TestRecordReadLater has a block of records that gives only errors in StepRecords, and is sound after it. A damaged
// record in it still has its line, and the records in it are still counted (ADR 0070 §5).
func TestRecordReadLater(t *testing.T) {
	t.Parallel()
	const late inode.Number = 302
	b := plainBucket(t, func(s *stock) {
		buildRich(s)
		s.putFile(late, tree.Root{}, 1)
		s.root(append(richEntries(), file("late", late))...)
		s.patchRecord(late, func(raw []byte) { raw[9] = 9 })
	})
	epoch, p := b.epoch(), b.view().inodeBlock(1)
	f := b.open()
	b.script(p.key(), asError(errStore))
	out := run(t, context.Background(), f, inspect.CheckOptions{Progress: atBegin(inspect.StepNames, func() { b.script(p.key()) })}, nil)
	out.wantErr(t, "read later", inspect.ErrIncomplete)
	out.wantFindings(t, "read later", p.finding(inspect.KindUnchecked, epoch, errStore),
		inspect.Finding{Kind: inspect.KindRecord, Epoch: epoch, Inode: late, Err: rule{record: inode.RuleType}}, pathOf(late, "/late"))
	out.wantDamaged(t, "read later", true)
	out.wantCounted(t, "read later", false)
	// The damaged record is not one of them.
	if out.result.Objects != richObjects {
		t.Errorf("Objects = %d, want the %d records in use (ADR 0070 §3)", out.result.Objects, richObjects)
	}
}

// TestFalseUsed has a file whose record says a far too small Used. That hides nothing, also not a missing chunk at the
// end of the file.
func TestFalseUsed(t *testing.T) {
	t.Parallel()
	const n inode.Number = 2
	b := plainBucket(t, func(s *stock) {
		root := s.tree(content(1, 200*chunkSize))
		root.Used = 1
		s.putFile(n, root, 1)
		s.root(file("used", n))
	})
	// The walk of the test would refuse the root too, so its Used is right here.
	v := b.view()
	root := v.record(n).Tree
	root.Used = root.Size
	_, chunks := v.walk(n, v.trees, root)
	gone := at(t, "a chunk", chunks, 199)
	b.lose(gone.key())
	for _, contents := range []bool{false, true} {
		what := fmt.Sprintf("Contents %v", contents)
		out := b.check(inspect.CheckOptions{Contents: contents})
		out.wantErr(t, what, nil)
		out.wantFindings(t, what,
			inspect.Finding{Kind: inspect.KindMalformed, Epoch: b.epoch(), Inode: n, Err: rule{tree: tree.RuleRootUsed}},
			gone.finding(inspect.KindMissing, b.epoch(), nil), pathOf(n, "/used"))
	}
}

// TestMisalignedInodeFile has a hole in the inode file that ends inside a block of records. So the two blocks behind it
// do not begin at a multiple of 65,536 bytes, and nobody can say which records they hold.
func TestMisalignedInodeFile(t *testing.T) {
	t.Parallel()
	const (
		length = inode.PerBlock * inode.Size
		shift  = inode.Size

		second inode.Number = 2 * inode.PerBlock
		third  inode.Number = 3 * inode.PerBlock
	)
	var want []place
	b := plainBucket(t, func(s *stock) {
		s.putFile(second, tree.Root{}, 1)
		s.putFile(third, tree.Root{}, 1)
		s.root(file("second", second), file("third", third))
		s.reshape = func(top tree.Root) tree.Root {
			e := s.entries(top)
			if len(e) != 4 || !e[1].Hole() || e[1].Span != length {
				s.t.Fatalf("the inode file has the entries %+v, and the test needs a block, a hole and two blocks", e)
			}
			last := s.plaintext(refOf(seal.KindInodeFile, e[3].Name))
			e[1].Span += shift
			e[3].Span -= shift
			e[3].Name = s.add(seal.KindInodeFile, last[:len(last)-shift]).Name
			top.Name = s.encode(0, e)
			top.Used -= shift
			want = []place{
				{off: length, length: length + shift},
				{ref: refOf(seal.KindInodeFile, e[2].Name), off: 2*length + shift, length: length},
				{ref: refOf(seal.KindInodeFile, e[3].Name), off: 3*length + shift, length: length - shift},
			}
			return top
		}
	})
	var findings []inspect.Finding
	for _, p := range want {
		findings = append(findings, p.finding(inspect.KindMalformed, b.epoch(), rule{tree: tree.RuleSpan}))
	}
	out := b.check(inspect.CheckOptions{})
	requests := b.seen()
	out.wantErr(t, "a misaligned inode file", inspect.ErrIncomplete)
	out.wantCounted(t, "a misaligned inode file", false)
	out.wantFindings(t, "a misaligned inode file", findings...)
	for _, p := range want[1:] {
		if n := gets(requests, p.key()); n != 0 {
			t.Errorf("the block at %d was fetched %d times, want never (ADR 0070 §5)", p.off, n)
		}
	}
}

// TestEntryReasons is the part of test 3 of ADR 0070 §11 for each Reason. The directory that holds the name has a path,
// and the object that it names has none.
func TestEntryReasons(t *testing.T) {
	t.Parallel()
	const n, other inode.Number = 20, 21
	inRoot := func(name string, n inode.Number, reason string) inspect.Finding {
		return entryOf(0, inode.Root, name, n, reason)
	}
	only := func(findings ...inspect.Finding) func(*view) []inspect.Finding {
		return func(*view) []inspect.Finding { return findings }
	}
	for _, c := range []struct {
		name  string
		build func(*stock)
		want  func(*view) []inspect.Finding
	}{
		{"free", func(s *stock) { s.root(file("name", 50)) }, only(inRoot("name", 50, "free"))},
		{"past the end", func(s *stock) { s.root(file("name", 5000)) }, only(inRoot("name", 5000, "free"))},
		{"a free directory", func(s *stock) { s.root(folder("name", 50)) }, only(inRoot("name", 50, "free"))},
		{"type", func(s *stock) {
			s.putFile(n, tree.Root{}, 1)
			s.root(entry("name", n, vfs.TypeLnk))
		}, only(inRoot("name", n, "type"))},
		{"type of a directory", func(s *stock) {
			s.putFile(n, tree.Root{}, 1)
			s.root(folder("name", n))
		}, only(inRoot("name", n, "type"))},
		// Its parent leads up to the root directory, so it is in no loop. An entry of the type of a file asks for no link of
		// the root directory.
		{"a directory with the type of a file", func(s *stock) {
			s.directory(n, inode.Root)
			s.root(file("name", n))
		}, only(inRoot("name", n, "type"))},
		{"parent", func(s *stock) {
			s.directory(n, other)
			s.directory(other, inode.Root)
			s.root(folder("name", n), folder("other", other))
		}, only(inRoot("name", n, "parent"))},
		{"twice in the parent", func(s *stock) {
			s.directory(n, inode.Root)
			s.root(folder("one", n), folder("two", n))
		}, func(v *view) []inspect.Finding {
			// The name with the larger cookie is the second one.
			return []inspect.Finding{inRoot(v.byCookie("one", "two")[1], n, "twice")}
		}},
		{"all beside each other", func(s *stock) {
			s.putFile(n, tree.Root{}, 2)
			s.root(file("one", 50), file("two", 51), file("good", n), entry("bad", n, vfs.TypeLnk))
		}, only(inRoot("one", 50, "free"), inRoot("two", 51, "free"), inRoot("bad", n, "type"))},
	} {
		parallel(t, c.name, func(t *testing.T) {
			b := plainBucket(t, c.build)
			want := slices.Clone(c.want(b.view()))
			for i := range want {
				want[i].Epoch = b.epoch()
			}
			want = append(want, pathOf(inode.Root, "/"))
			for _, workers := range []int{0, 1} {
				out := b.check(inspect.CheckOptions{Workers: workers})
				out.wantErr(t, c.name, nil)
				out.wantDamaged(t, c.name, true)
				out.wantFindings(t, c.name, want...)
				out.wantAllPaths(t, c.name, true)
				out.wantCounted(t, c.name, true)
				// Every object has a name, right or wrong.
				if out.result.Unreached != 0 {
					t.Errorf("%s: Unreached = %d, want 0 (ADR 0070 §5)", c.name, out.result.Unreached)
				}
			}
		})
	}
}

// TestNamesInTwoDirectories has a directory with a name in each of two others. Which name is the second one does not
// depend on the order in which they are read (ADR 0070 §5).
func TestNamesInTwoDirectories(t *testing.T) {
	t.Parallel()
	const before, low, high, after, n inode.Number = 19, 20, 21, 22, 40
	path := map[inode.Number]string{low: "/low", high: "/high"}
	build := func(parent inode.Number, name map[inode.Number]string) func(*stock) {
		return func(s *stock) {
			s.directory(n, parent)
			s.directory(before, inode.Root)
			// The long names give each of the two a leaf of its own.
			s.directory(low, inode.Root, folder(name[low], n))
			s.directory(high, inode.Root, folder(name[high], n))
			s.directory(after, inode.Root)
			s.root(folder("before", before), folder("low", low), folder("high", high), folder("after", after))
		}
	}
	for _, c := range []struct {
		name   string
		parent inode.Number
		reason map[inode.Number]string // by the directory with the name
	}{
		{"the right name is in the lower one", low, map[inode.Number]string{high: "twice"}},
		{"the right name is in the higher one", high, map[inode.Number]string{low: "twice"}},
		{"both are elsewhere, and the parent is before them", before, map[inode.Number]string{low: "parent", high: "twice"}},
		{"both are elsewhere, and the parent is after them", after, map[inode.Number]string{low: "parent", high: "twice"}},
	} {
		// The names are ordered by their directory first, and only then by their cookie. So the lower directory has the name
		// with the lower cookie in one case, and the one with the higher cookie in the other.
		for _, isLowerCookie := range []bool{true, false} {
			parallel(t, fmt.Sprintf("%s, the lower one has the lower cookie %v", c.name, isLowerCookie), func(t *testing.T) {
				name := map[inode.Number]string{}
				b := plainBucket(t, func(s *stock) {
					names := s.byCookie(longName(1), longName(2))
					if !isLowerCookie {
						slices.Reverse(names)
					}
					name[low], name[high] = names[0], names[1]
					build(c.parent, name)(s)
				})
				var want []inspect.Finding
				for directory, reason := range c.reason {
					want = append(want, entryOf(b.epoch(), directory, name[directory], n, reason), pathOf(directory, path[directory]))
				}
				check := func(what string, workers int) {
					t.Helper()
					out := b.check(inspect.CheckOptions{Workers: workers})
					out.wantErr(t, what, nil)
					out.wantFindings(t, what, want...)
					out.wantAllPaths(t, what, true)
				}
				check("the default", 0)
				// One worker reads the lower one first.
				check("one worker", 1)

				v := b.view()
				on, isFirst := higherFirst(v.leaf(low, 0).key(), v.leaf(high, 0).key(), limit/4)
				b.hook(on)
				check("the higher one first", 0)
				if !isFirst() {
					t.Error("the higher directory was not read first, and the test needs it")
				}
			})
		}
	}
}

// TestCounts is the part of test 3 of ADR 0070 §11 for links, Unreached and totals.
func TestCounts(t *testing.T) {
	t.Parallel()
	const n inode.Number = 20

	parallel(t, "links of a file", func(t *testing.T) {
		// From 31 names on, an object can be counted in another way (ADR 0070 §8).
		for _, c := range []struct{ record, names int }{{3, 1}, {1, 2}, {2, 3}, {2, 4}, {30, 31}, {31, 30}, {31, 32}, {31, 31}} {
			b := plainBucket(t, func(s *stock) {
				s.putFile(n, tree.Root{}, uint32(c.record))
				var names []dir.Entry
				for i := range c.names {
					names = append(names, file(fmt.Sprint("name", i), n))
				}
				s.root(names...)
			})
			out := b.check(inspect.CheckOptions{})
			what := fmt.Sprintf("%d links and %d names", c.record, c.names)
			out.wantErr(t, what, nil)
			out.wantCounted(t, what, true)
			if c.record == c.names {
				out.wantFindings(t, what)
				continue
			}
			out.lines().wantFindings(t, what, inspect.Finding{Kind: inspect.KindLinks, Epoch: b.epoch(), Inode: n,
				Want: uint64(c.record), Got: uint64(c.names)})
			if paths := out.only(inspect.KindPath); len(paths) != 1 || !strings.HasPrefix(paths[0].Name, "/name") {
				t.Errorf("%s: the paths are %+v, want one of a name (ADR 0070 §7)", what, paths)
			}
		}
	})

	parallel(t, "links of a directory", func(t *testing.T) {
		b := plainBucket(t, func(s *stock) {
			s.putDir(n, inode.Root, dir.Root{}, 3)
			s.root(folder("name", n))
		})
		out := b.check(inspect.CheckOptions{})
		out.wantErr(t, "a directory", nil)
		// The directory is empty, so it needs 2.
		out.wantFindings(t, "a directory", inspect.Finding{Kind: inspect.KindLinks, Epoch: b.epoch(), Inode: n, Want: 5, Got: 2},
			pathOf(n, "/name"))
	})

	parallel(t, "an object without a name", func(t *testing.T) {
		b := plainBucket(t, func(s *stock) {
			s.putFile(n, s.tree(content(1, 200)), 1)
			s.directory(n+1, inode.Root)
		})
		out := b.check(inspect.CheckOptions{})
		out.wantErr(t, "without a name", nil)
		out.wantFindings(t, "without a name")
		out.wantResult(t, "without a name", inspect.Result{Epoch: b.epoch(), Objects: 3, Chunks: 1, IsCounted: true, Unreached: 2,
			HasAllPaths: true})
	})

	parallel(t, "totals", func(t *testing.T) {
		var stored, counted inode.FileRecord
		b := plainBucket(t, func(s *stock) {
			buildRich(s)
			s.total = func(r *inode.FileRecord) {
				counted = *r
				r.Inodes++
				r.Bytes += 4
				stored = *r
			}
		})
		out := b.check(inspect.CheckOptions{})
		out.wantErr(t, "wrong totals", nil)
		out.wantDamaged(t, "wrong totals", false)
		out.wantFindings(t, "wrong totals", inspect.Finding{Kind: inspect.KindTotals, Epoch: b.epoch(),
			Totals: [2][2]uint64{{stored.Inodes, stored.Bytes}, {counted.Inodes, counted.Bytes}}})
	})
}

// buildLoop makes two directories that are each the parent of the other, below no other one.
func buildLoop(s *stock, n inode.Number, more ...dir.Entry) {
	s.directory(n, n+1, append(more, folder("b", n+1))...)
	s.directory(n+1, n, folder("a", n))
}

// TestLoops is the part of test 3 of ADR 0070 §11 for loop.
func TestLoops(t *testing.T) {
	t.Parallel()
	const n inode.Number = 20
	b := plainBucket(t, func(s *stock) { buildLoop(s, n) })
	out := b.check(inspect.CheckOptions{})
	out.wantErr(t, "a loop", nil)
	out.wantCounted(t, "a loop", true)
	out.wantAllPaths(t, "a loop", true)
	out.wantFindings(t, "a loop",
		inspect.Finding{Kind: inspect.KindLoop, Epoch: b.epoch(), Inode: n}, inspect.Finding{Kind: inspect.KindLoop, Epoch: b.epoch(), Inode: n + 1},
		pathOf(n, ""), pathOf(n+1, ""))
}

// TestLostInodeBlock is the part of test 3 of ADR 0070 §11 for a lost block of the inode file: what cannot be known
// gives no line, and an entry whose record was read still does.
func TestLostInodeBlock(t *testing.T) {
	t.Parallel()
	b := plainBucket(t, func(s *stock) {
		buildLoop(s, 20)
		s.putFile(2, tree.Root{}, 7)
		s.putFile(300, tree.Root{}, 7)
		s.root(file("links", 2), file("lost-links", 300), file("lost-free", 301), entry("lost-type", 300, vfs.TypeLnk), file("free", 50))
	})
	sound := b.check(inspect.CheckOptions{})
	if len(sound.only(inspect.KindLinks)) == 0 || len(sound.only(inspect.KindLoop)) != 2 || len(sound.only(inspect.KindEntry)) != 3 {
		t.Fatalf("before the loss the findings are %+v, and the test needs links, two loops and three entries", sound.findings)
	}

	epoch, p := b.epoch(), b.view().inodeBlock(1)
	b.lose(p.key())
	out := b.check(inspect.CheckOptions{})
	out.wantErr(t, "a lost block", inspect.ErrIncomplete)
	out.wantCounted(t, "a lost block", false)
	out.lines().wantFindings(t, "a lost block", p.finding(inspect.KindMissing, epoch, nil),
		entryOf(epoch, inode.Root, "free", 50, "free"))
}

// TestManyFindingsAtOnce is the rest of test 2 of ADR 0070 §11: all other findings of the same bucket come too.
func TestManyFindingsAtOnce(t *testing.T) {
	t.Parallel()
	b := newBucket(t, secretOf(1), seal.CompressionDeflate)
	b.edit(func(s *stock) {
		buildRich(s)
		s.patchRecord(richLink, func(raw []byte) { raw[9] = 9 })
	})
	epoch, v := b.epoch(), b.view()
	chunk, zeros, node := v.chunk(richChunks, 2), v.chunk(richZeros, 0), v.node(richHoles)
	small, large := v.leaf(richSub, 0), v.leaf(richBig, 0)
	b.lose(chunk.key())
	b.change(zeros.key(), damaged)
	b.lose(node.key())
	b.change(small.key(), damaged)
	b.lose(large.key())

	out := b.check(inspect.CheckOptions{Contents: true})
	out.wantErr(t, "many findings", inspect.ErrIncomplete)
	out.wantCounted(t, "many findings", false)
	out.wantFindings(t, "many findings",
		chunk.finding(inspect.KindMissing, epoch, nil), pathOf(richChunks, "/chunks"),
		zeros.finding(inspect.KindDamaged, epoch, nil), pathOf(richZeros, "/zeros"),
		node.finding(inspect.KindMissing, epoch, nil), pathOf(richHoles, "/holes"),
		small.finding(inspect.KindDamaged, epoch, nil), pathOf(richSub, "/sub"),
		large.finding(inspect.KindMissing, epoch, nil), pathOf(richBig, "/big"),
		inspect.Finding{Kind: inspect.KindRecord, Epoch: epoch, Inode: richLink, Err: rule{record: inode.RuleType}},
		pathOf(richLink, "/link"))
}

// TestKeyThatIsNoChunk is test 15 of ADR 0070 §11: a key that is almost that of a chunk does not hide that the chunk
// is gone.
func TestKeyThatIsNoChunk(t *testing.T) {
	t.Parallel()
	b := plainBucket(t, buildRich)
	epoch := b.epoch()
	// The name of some chunk has a letter, but for a chance of 1 in 10^13 for each one. So choose one that has.
	_, chunks := b.view().file(richChunks)
	i := slices.IndexFunc(chunks, func(p place) bool { return upperKey(p.key()) != p.key() })
	if i < 0 {
		t.Fatal("no name of a chunk has a letter, and the test needs one")
	}
	gone := chunks[i]
	body, err := b.object(gone.key())
	must(t, "the chunk", err)
	b.lose(gone.key())
	for name, key := range map[string]string{
		"longer":            gone.key() + ".bad",
		"one digit more":    gone.key() + "0",
		"shorter":           gone.key()[:len(gone.key())-1],
		"in upper case":     upperKey(gone.key()),
		"under another one": "b/" + gone.key(),
	} {
		b.put(key, bytes.Clone(body))
		out := b.check(inspect.CheckOptions{})
		out.wantErr(t, name, nil)
		out.wantFindings(t, name, gone.finding(inspect.KindMissing, epoch, nil), pathOf(richChunks, "/chunks"))
		b.lose(key)
	}
}

func upperKey(key string) string { return "b/" + strings.ToUpper(strings.TrimPrefix(key, "b/")) }
