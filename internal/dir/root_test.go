package dir

// Test 5 of ADR 0066 §12: CheckRoot.
//
// Spec: ADR 0066 §2 (the four forms), §9 (the rules of a root and their order,
// and the rules of the entries in the Inline form) and §11 (CheckRoot and
// MalformedError), in
// docs/adr/0066-a-directory-is-sorted-by-a-keyed-hash-and-cut-by-halving-so-equal-entries-give-an-equal-tree.md.

import (
	"errors"
	"fmt"
	"math"
	"strings"
	"testing"

	"strata/internal/block"
	"strata/internal/seal"
	"strata/internal/vfs"
)

// rootNone and rootNamed are the two names of a root that the rules tell apart.
var (
	rootNone  seal.Name
	rootNamed = seal.Name{31: 1}
)

// rootCase is a root, and the rule that refuses it, or 0 if it is accepted.
type rootCase struct {
	what string
	root Root
	rule Rule
}

func rootRun(t *testing.T, cases []rootCase) {
	t.Helper()
	for _, tc := range cases {
		rootWantRule(t, "CheckRoot of "+tc.what, CheckRoot(tc.root), tc.rule)
	}
}

// rootWantRule checks that err is a *MalformedError with rule and a zero Ref, or
// nil for the rule 0.
func rootWantRule(t *testing.T, what string, err error, rule Rule) {
	t.Helper()
	if rule == 0 {
		if err != nil {
			t.Errorf("%s = %v, want nil (ADR 0066 §9)", what, err)
		}
		return
	}
	var m *MalformedError
	if !errors.As(err, &m) || m == nil {
		t.Errorf("%s = %v, want a *MalformedError with rule %v (ADR 0066 §9, §11)", what, err, rule)
		return
	}
	if m.Rule != rule {
		t.Errorf("%s names the rule %v, want %v: the first rule that fails is named (ADR 0066 §9)", what, m.Rule, rule)
	}
	if m.Ref != (block.Ref{}) {
		t.Errorf("%s gives the Ref %v, want the zero Ref (ADR 0066 §11)", what, m.Ref)
	}
	if m.Rule == RuleVersion {
		t.Errorf("%s names RuleVersion, but a root has no version (ADR 0066 §9)", what)
	} else if wrong := fakeSort(err, 0); wrong != "" {
		t.Errorf("%s = %v, but %s (ADR 0066 §11, ADR 0067 §12)", what, err, wrong)
	}
}

// rootEntry is a sound entry with the cookie of hash and c.
func rootEntry(hash, c uint64, name string) Entry {
	return Entry{Cookie: hash<<7 | c, Number: 700, Type: vfs.TypeReg, Name: name}
}

// rootInline is a root in the Inline form that says count, with these entries
// packed. It checks nothing.
func rootInline(count uint32, entries ...Entry) Root {
	raw := tripRawEntries(entries)
	r := Root{Size: uint64(len(raw)), Count: count}
	copy(r.Inline[:], raw)
	return r
}

// rootSet is r with the byte i of Inline set to v.
func rootSet(r Root, i int, v byte) Root {
	r.Inline[i] = v
	return r
}

// rootSized is a root above the Inline form, with the depth and the name that
// are right for size.
func rootSized(size uint64, count uint32) Root {
	r := Root{Size: size, Count: count, Name: rootNamed}
	if size > 65520 {
		r.Depth = 1
	}
	return r
}

// TestRootAccepts covers ADR 0066 §2 and §9: the zero Root, and sound roots of
// each form.
func TestRootAccepts(t *testing.T) {
	long := strings.Repeat("x", 78)
	cases := []rootCase{
		{"the zero Root", Root{}, 0},
		{"one entry of 19 bytes", rootInline(1, rootEntry(1, 0, "a")), 0},
		{"one entry of 96 bytes", rootInline(1, rootEntry(1, 0, long)), 0},
		{"five entries of 95 bytes together", rootInline(5, rootEntry(1, 0, "a"), rootEntry(1, 1, "b"), rootEntry(2, 0, "c"),
			rootEntry(3, 127, "d"), rootEntry(1<<56-1, 127, "e")), 0},
		{"five entries of 96 bytes together", rootInline(5, rootEntry(1, 0, "a"), rootEntry(1, 1, "b"), rootEntry(2, 0, "c"),
			rootEntry(3, 127, "d"), rootEntry(1<<56-1, 127, "ef")), 0},
		{"equal names with different hashes, which only RuleHash refuses", rootInline(2, rootEntry(1, 0, "a"),
			rootEntry(2, 0, "a")), 0},
		{"names that are not UTF-8, or begin with dots", rootInline(3, rootEntry(1, 0, "\xff\xfe"), rootEntry(1, 1, "..."),
			rootEntry(1, 2, ".a")), 0},
		{"a leaf of 97 bytes", rootSized(97, 1), 0},
		{"a leaf of 65,520 bytes", rootSized(65520, 1000), 0},
	}
	for depth := uint32(1); depth <= 3; depth++ {
		r := rootSized(65521, 1000)
		r.Depth = depth
		cases = append(cases, rootCase{fmt.Sprintf("a tree of 65,521 bytes and depth %d", depth), r, 0})
	}
	for _, number := range []uint64{2, 1<<39 - 1} {
		for _, typ := range []vfs.FileType{vfs.TypeReg, vfs.TypeDir, vfs.TypeLnk} {
			e := Entry{Cookie: 128, Number: number, Type: typ, Name: "a"}
			cases = append(cases, rootCase{fmt.Sprintf("an entry with the number %d and the type %d", number, typ), rootInline(1, e), 0})
		}
	}
	rootRun(t, cases)
}

// TestRootForms covers ADR 0066 §2, §9 and §12, test 5: each limit of the size,
// with the right form and with every wrong one.
func TestRootForms(t *testing.T) {
	const (
		small = iota // Empty or Inline
		leaf
		tree
	)
	var cases []rootCase
	for _, s := range []struct {
		root Root
		form int
	}{
		{Root{}, small},
		{rootInline(1, rootEntry(1, 0, "a")), small},
		{rootInline(1, rootEntry(1, 0, strings.Repeat("x", 78))), small},
		{Root{Size: 97, Count: 1}, leaf},
		{Root{Size: 65520, Count: 1000}, leaf},
		{Root{Size: 65521, Count: 1000}, tree},
	} {
		for _, name := range []seal.Name{rootNone, rootNamed} {
			for _, depth := range []uint32{0, 1, 2, 3, 4, math.MaxUint32} {
				named := name != rootNone
				var right bool
				switch s.form {
				case small:
					right = !named && depth == 0
				case leaf:
					right = named && depth == 0
				case tree:
					right = named && depth >= 1
				}
				rule := RuleRootShape
				if right {
					rule = 0
				}
				if depth > 3 {
					rule = RuleRootDepth
				}
				r := s.root
				r.Name, r.Depth = name, depth
				cases = append(cases, rootCase{fmt.Sprintf("size %d, depth %d, with a name %v", r.Size, depth, named), r, rule})
			}
		}
	}
	rootRun(t, cases)
}

// TestRootCount covers RuleRootSize of ADR 0066 §9: the size is from 19 × count to
// 273 × count. Products that wrap at 2^32 must not change the answer.
func TestRootCount(t *testing.T) {
	var cases []rootCase
	add := func(r Root, rule Rule) {
		cases = append(cases, rootCase{fmt.Sprintf("size %d with count %d", r.Size, r.Count), r, rule})
	}

	// The counts at both ends for one size.
	for _, size := range []uint64{97, 65520, 65521, 1 << 32, 1<<32 + 1} {
		least, most := uint32((size+272)/273), uint32(size/19)
		add(rootSized(size, least-1), RuleRootSize)
		add(rootSized(size, least), 0)
		add(rootSized(size, most), 0)
		add(rootSized(size, most+1), RuleRootSize)
	}
	// The Inline form has its entries. So only the wrong counts are here, and
	// TestRootAccepts has the right ones.
	short, long := rootEntry(1, 0, "a"), rootEntry(1, 0, strings.Repeat("x", 78))
	add(rootInline(0, short), RuleRootSize)
	add(rootInline(2, short), RuleRootSize)
	add(rootInline(0, long), RuleRootSize)
	add(rootInline(6, long), RuleRootSize)

	// No entry has under 19 bytes, and an empty directory has none.
	add(Root{Count: 1}, RuleRootSize)
	add(Root{Count: math.MaxUint32}, RuleRootSize)
	for _, size := range []uint64{1, 18} {
		add(Root{Size: size}, RuleRootSize)
		add(Root{Size: size, Count: 1}, RuleRootSize)
	}

	// The sizes at both ends for one count. 19 times 226,050,911 is 2^32 + 13,
	// and 273 times 15,732,700 is just above 2^32.
	for _, count := range []uint32{3449, 15732700, 226050910, 226050911, 1 << 31, math.MaxUint32} {
		n := uint64(count)
		add(rootSized(19*n-1, count), RuleRootSize)
		add(rootSized(19*n, count), 0)
		add(rootSized(273*n, count), 0)
		add(rootSized(273*n+1, count), RuleRootSize)
	}
	add(rootSized(65521, 226050911), RuleRootSize)

	// A size that is right only in its lower bits.
	for _, more := range []uint64{1 << 32, 1 << 48, 1 << 63} {
		add(rootSized(more+19*4000, 4000), RuleRootSize)
	}
	for _, size := range []uint64{1<<48 - 1, 1 << 48, 1<<48 + 1, math.MaxUint64} {
		add(rootSized(size, 1), RuleRootSize)
		add(rootSized(size, math.MaxUint32), RuleRootSize)
	}
	rootRun(t, cases)
}

// TestRootInlineBytes covers RuleRootInline of ADR 0066 §9: each byte that must
// be zero by the table of the forms in §2.
func TestRootInlineBytes(t *testing.T) {
	five := rootInline(5, rootEntry(1, 0, "a"), rootEntry(1, 1, "b"), rootEntry(1, 2, "c"), rootEntry(1, 3, "d"),
		rootEntry(1, 4, "e"))
	for _, s := range []struct {
		what string
		root Root
		from int
	}{
		{"an empty directory", Root{}, 0},
		{"an inline directory of 19 bytes", rootInline(1, rootEntry(1, 0, "a")), 19},
		{"an inline directory of 95 bytes", five, 95},
		{"a leaf", rootSized(97, 1), 0},
		{"a tree", rootSized(65521, 1000), 0},
	} {
		rootRun(t, []rootCase{{s.what, s.root, 0}})
		for i := s.from; i < 96; i++ {
			for _, v := range []byte{1, 0x80, 0xff} {
				what := fmt.Sprintf("%s with byte %d of Inline %#x", s.what, i, v)
				rootRun(t, []rootCase{{what, rootSet(s.root, i, v), RuleRootInline}})
			}
		}
	}
}

// TestRootInlineEntries covers ADR 0066 §9: in the Inline form the entries are
// judged by the rules from RuleEntry to RuleEnd, with the range Ω. RuleRange can
// refuse none, since each cookie that passes RuleCookie has a hash in Ω.
func TestRootInlineEntries(t *testing.T) {
	a := rootEntry(5, 3, "a")

	// An entry without a name, and a byte so that the size is that of an entry.
	noName := rootInline(1, rootEntry(1, 0, ""))
	noName.Size = 19

	// The entry says 2 bytes of name, and the directory ends after the first.
	pastEnd := rootInline(1, rootEntry(1, 0, "a\x00"))
	pastEnd.Size = 19

	cases := []rootCase{
		{"a name of 0 bytes", noName, RuleEntry},
		{"an entry that runs past the size", pastEnd, RuleEntry},
		{"a count above the entries", rootInline(2, rootEntry(1, 0, strings.Repeat("x", 78))), RuleEntry},
		{"a second entry with a name of 0 bytes", rootInline(2, rootEntry(5, 3, "ab"), rootEntry(6, 0, "")), RuleEntry},
		{"an equal cookie", rootInline(2, a, rootEntry(5, 3, "b")), RuleOrder},
		{"a lower c", rootInline(2, a, rootEntry(5, 2, "b")), RuleOrder},
		{"a lower hash", rootInline(2, a, rootEntry(4, 127, "b")), RuleOrder},
		{"an equal name with an equal hash", rootInline(2, a, rootEntry(5, 4, "a")), RuleDuplicate},
		{"an equal name after another with an equal hash", rootInline(3, a, rootEntry(5, 4, "b"), rootEntry(5, 5, "a")),
			RuleDuplicate},
		{"an entry after the count", rootInline(1, a, rootEntry(6, 0, "b")), RuleEnd},
	}
	for _, cookie := range []uint64{0, 1, 2, 127, 1 << 63, 1<<63 + 128, math.MaxUint64} {
		e := a
		e.Cookie = cookie
		cases = append(cases, rootCase{fmt.Sprintf("the cookie %#x", cookie), rootInline(1, e), RuleCookie},
			rootCase{fmt.Sprintf("the cookie %#x in the second entry", cookie), rootInline(2, a, e), RuleCookie})
	}
	for _, number := range []uint64{0, 1, 1 << 39, math.MaxUint64} {
		e := rootEntry(6, 0, "b")
		e.Number = number
		cases = append(cases, rootCase{fmt.Sprintf("the number %d", number), rootInline(1, e), RuleNumber},
			rootCase{fmt.Sprintf("the number %d in the second entry", number), rootInline(2, a, e), RuleNumber})
	}
	for _, typ := range []vfs.FileType{0, 3, 4, 6, 7, 255} {
		e := rootEntry(6, 0, "b")
		e.Type = typ
		cases = append(cases, rootCase{fmt.Sprintf("the type %d", typ), rootInline(1, e), RuleType},
			rootCase{fmt.Sprintf("the type %d in the second entry", typ), rootInline(2, a, e), RuleType})
	}
	for _, name := range []string{"/", "a/b", "\x00", "a\x00", ".", ".."} {
		e := rootEntry(6, 0, name)
		cases = append(cases, rootCase{fmt.Sprintf("the name %q", name), rootInline(1, e), RuleName},
			rootCase{fmt.Sprintf("the name %q in the second entry", name), rootInline(2, a, e), RuleName})
	}
	rootRun(t, cases)
}

// TestRootNamesTheFirstFault covers the order of the rules in ADR 0066 §9: those
// of the root first, and then the entries from the first, each by all its rules.
func TestRootNamesTheFirstFault(t *testing.T) {
	bad := func(cookie, number uint64, typ vfs.FileType, name string) Entry {
		return Entry{Cookie: cookie, Number: number, Type: typ, Name: name}
	}
	good := rootEntry(5, 3, "a")

	noName := rootInline(1, bad(0, 0, 0, ""))
	noName.Size = 19

	rootRun(t, []rootCase{
		{"depth and size", Root{Size: 65521, Depth: 4, Name: rootNamed}, RuleRootDepth},
		{"depth and shape", Root{Depth: 4}, RuleRootDepth},
		{"depth and inline", rootSet(Root{Size: 65521, Count: 1000, Depth: 4, Name: rootNamed}, 0, 1), RuleRootDepth},
		{"size and shape", Root{Size: 19, Name: rootNamed}, RuleRootSize},
		{"size and inline", rootSet(Root{Size: 97, Name: rootNamed}, 95, 1), RuleRootSize},
		{"shape and inline", rootSet(Root{Name: rootNamed}, 0, 1), RuleRootShape},
		{"shape and an entry", Root{Size: 19, Count: 1, Depth: 1}, RuleRootShape},
		{"inline and an entry", rootSet(rootInline(1, bad(0, 0, 0, "/")), 19, 1), RuleRootInline},

		{"entry and cookie", noName, RuleEntry},
		{"cookie and number", rootInline(1, bad(0, 0, 1, "a")), RuleCookie},
		{"cookie and order", rootInline(2, good, bad(0, 2, 1, "b")), RuleCookie},
		{"order and number", rootInline(2, good, bad(128, 0, 1, "b")), RuleOrder},
		{"number and type", rootInline(1, bad(128, 0, 0, "a")), RuleNumber},
		{"type and name", rootInline(1, bad(128, 2, 0, "/")), RuleType},
		{"the name of the first and the cookie of the second", rootInline(2, bad(128, 2, 1, "/"), bad(0, 2, 1, "b")), RuleName},
		{"the type of the second and a duplicate", rootInline(2, good, bad(5<<7|4, 2, 0, "a")), RuleType},
		{"duplicate and end", rootInline(2, good, rootEntry(5, 4, "a"), rootEntry(5, 5, "b")), RuleDuplicate},
		{"name and end", rootInline(1, bad(128, 2, 1, ".."), good), RuleName},
	})
}
