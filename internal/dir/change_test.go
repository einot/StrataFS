package dir

// Test 28 of ADR 0066 §12, and the other small parts of the package: Size,
// Shrinks and Grows, the ranges, the texts of the rules and the errors, the
// constants, and the arguments of New.
//
// Spec: ADR 0066 §1 (the cookie), §3 (a range and its halves), §11 (the
// declarations) and §12 (test 28), in
// docs/adr/0066-a-directory-is-sorted-by-a-keyed-hash-and-cut-by-halving-so-equal-entries-give-an-equal-tree.md,
// and ADR 0064 §12 for the texts, in
// docs/adr/0064-a-file-tree-is-a-doubling-grid-so-equal-bytes-give-an-equal-tree.md.

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"strata/internal/block"
	"strata/internal/seal"
)

// TestChangeSize covers Entry.Size of ADR 0066 §11.
func TestChangeSize(t *testing.T) {
	for _, tc := range []struct {
		what  string
		entry Entry
		want  int
	}{
		{"the zero Entry", Entry{}, 0},
		{"a name of 1 byte", rootEntry(1, 0, "a"), 19},
		{"a name of 2 bytes that are one letter", rootEntry(1, 0, "é"), 20},
		{"a name of 20 bytes", rootEntry(1, 0, strings.Repeat("x", 20)), 38},
		{"a name of 255 bytes", rootEntry(1, 0, strings.Repeat("x", 255)), 273},
	} {
		if got := tc.entry.Size(); got != tc.want {
			t.Errorf("Size of %s = %d, want %d (ADR 0066 §11)", tc.what, got, tc.want)
		}
	}
}

// TestChangeShrinksAndGrows covers ADR 0066 §11 and §12, test 28.
func TestChangeShrinksAndGrows(t *testing.T) {
	short, long := rootEntry(1, 0, "a"), rootEntry(1, 0, "ab")
	other := short
	other.Number, other.Type = 3, 2
	renamed := rootEntry(1, 0, "b")
	for _, tc := range []struct {
		what           string
		old, new       Entry
		shrinks, grows bool
	}{
		{"nothing for nothing", Entry{}, Entry{}, false, false},
		{"an added entry", Entry{}, short, false, true},
		{"a removed entry", short, Entry{}, true, false},
		{"an equal entry", short, short, false, false},
		{"another number and type", short, other, false, false},
		{"another name of equal length", short, renamed, false, false},
		{"a longer name", short, long, false, true},
		{"a shorter name", long, short, true, false},
	} {
		c := Change{Cookie: 128, Old: tc.old, New: tc.new}
		if got := c.Shrinks(); got != tc.shrinks {
			t.Errorf("Shrinks of %s = %v, want %v (ADR 0066 §11, §12 test 28)", tc.what, got, tc.shrinks)
		}
		if got := c.Grows(); got != tc.grows {
			t.Errorf("Grows of %s = %v, want %v (ADR 0066 §11, §12 test 28)", tc.what, got, tc.grows)
		}
	}
}

// changeRanges is ranges of 0, 1, 55 and 56 bits, at both ends of Ω and, for the
// short ones, inside it. The lengths are the choice of this test.
func changeRanges() []Range {
	return []Range{
		{Start: 0, Bits: 0},
		{Start: 1, Bits: 0},
		{Start: 0x01020304050607, Bits: 0},
		{Start: 1<<56 - 1, Bits: 0},
		{Start: 0, Bits: 1},
		{Start: 0x01020304050606, Bits: 1},
		{Start: 1<<56 - 2, Bits: 1},
		{Start: 0, Bits: 55},
		{Start: 1 << 55, Bits: 55},
		{Start: 0, Bits: 56},
	}
}

// TestChangeContains covers Range.Contains of ADR 0066 §11 and §12, test 28: both
// ends of a range, and one hash outside each, with every value of c (§1). A
// cookie with bit 63 has no hash of 56 bits, so no range contains it.
func TestChangeContains(t *testing.T) {
	const top = uint64(1) << 63
	check := func(r Range, hash uint64, want bool) {
		t.Helper()
		for c := range uint64(128) {
			cookie := hash<<7 | c
			if got := r.Contains(cookie); got != want {
				t.Errorf("%+v contains the cookie %#x of the hash %#x: %v, want %v (ADR 0066 §1, §11)", r, cookie, hash, got, want)
			}
			if r.Contains(cookie | top) {
				t.Errorf("%+v contains the cookie %#x, want false: bit 63 of a cookie is 0 (ADR 0066 §1)", r, cookie|top)
			}
		}
	}
	for _, r := range append(changeRanges(), Whole()) {
		last := r.Start + (uint64(1)<<r.Bits - 1)
		check(r, r.Start, true)
		check(r, last, true)
		if r.Start > 0 {
			check(r, r.Start-1, false)
		}
		if last < 1<<56-1 {
			check(r, last+1, false)
		}
		if r.Contains(top) || r.Contains(1<<64-1) {
			t.Errorf("%+v contains 2^63 or 2^64 - 1, want neither (ADR 0066 §1)", r)
		}
	}
}

// TestChangeWhole covers Whole of ADR 0066 §11.
func TestChangeWhole(t *testing.T) {
	if got := Whole(); got != (Range{Start: 0, Bits: 56}) {
		t.Errorf("Whole() = %+v, want Range{0, 56} (ADR 0066 §11)", got)
	}
	if !Whole().Contains(128) || !Whole().Contains(LastCookie) {
		t.Errorf("Whole() does not contain the least cookie 128 and LastCookie, want both (ADR 0066 §1, §11)")
	}
}

// TestChangeHalves covers ADR 0066 §3: the halves of a range are ranges of one
// bit less, side by side, and together they are the range.
func TestChangeHalves(t *testing.T) {
	ranges := append(changeRanges(), Whole(), Range{Start: 3 << 20, Bits: 20}, Range{Start: 1<<56 - 4, Bits: 2})
	for _, r := range ranges {
		if r.Bits == 0 {
			continue
		}
		low, high := r.halves()
		if low.Bits != r.Bits-1 || high.Bits != r.Bits-1 {
			t.Errorf("the halves of %+v are %+v and %+v, want one bit less in each (ADR 0066 §3)", r, low, high)
			continue
		}
		half := uint64(1) << low.Bits
		if low.Start != r.Start || high.Start != low.Start+half {
			t.Errorf("the halves of %+v are %+v and %+v, want the first from its start, and the second directly after it (ADR 0066 §3)", r,
				low, high)
		}
		if end, want := high.Start+half, r.Start+uint64(1)<<r.Bits; end != want {
			t.Errorf("the halves of %+v end before %#x, want %#x: they cover the range (ADR 0066 §3)", r, end, want)
		}
	}
}

// TestChangeRules covers the numbers of the rules in ADR 0066 §11, and their
// texts, which follow ADR 0064 §12 and its test surface.
func TestChangeRules(t *testing.T) {
	for i, tc := range []struct {
		rule Rule
		text string
	}{
		{0, "Rule(0)"},
		{RuleLength, "Length"},
		{RuleMagic, "Magic"},
		{RuleVersion, "Version"},
		{RuleLevel, "Level"},
		{RuleCount, "Count"},
		{RuleReserved, "Reserved"},
		{RuleEntry, "Entry"},
		{RuleCookie, "Cookie"},
		{RuleOrder, "Order"},
		{RuleRange, "Range"},
		{RuleNumber, "Number"},
		{RuleType, "Type"},
		{RuleName, "Name"},
		{RuleDuplicate, "Duplicate"},
		{RuleEnd, "End"},
		{RuleHole, "Hole"},
		{RuleSum, "Sum"},
		{RuleGrid, "Grid"},
		{RuleChild, "Child"},
		{RuleHash, "Hash"},
		{RuleRootDepth, "RootDepth"},
		{RuleRootSize, "RootSize"},
		{RuleRootShape, "RootShape"},
		{RuleRootInline, "RootInline"},
		{25, "Rule(25)"},
	} {
		if int(tc.rule) != i {
			t.Errorf("the number of the rule %s is %d, want %d (ADR 0066 §11)", tc.text, uint8(tc.rule), i)
		}
		if got := tc.rule.String(); got != tc.text {
			t.Errorf("rule %d prints as %q, want %q (ADR 0066 §11, ADR 0064 §12)", i, got, tc.text)
		}
	}
	if got := Rule(255).String(); got != "Rule(255)" {
		t.Errorf("rule 255 prints as %q, want %q (ADR 0066 §11, ADR 0064 §12)", got, "Rule(255)")
	}
}

// TestChangeMalformedError covers the texts of ADR 0066 §11 by ADR 0064 §12, with
// and without a Ref, and of ADR 0067 §13 test 34. The error wraps seal.ErrNewer for
// RuleVersion, and ErrMalformed for every other rule.
func TestChangeMalformedError(t *testing.T) {
	hex := strings.Repeat("0f", 32)
	n := seal.Name(bytes.Repeat([]byte{0x0f}, 32))
	leaf, node := block.Ref{Kind: seal.KindDirent, Name: n}, block.Ref{Kind: seal.KindIndirect, Name: n}
	for _, tc := range []struct {
		err  *MalformedError
		want string
	}{
		{&MalformedError{Rule: RuleRootInline}, "malformed directory: rule RootInline"},
		{&MalformedError{Rule: RuleMagic}, "malformed directory: rule Magic"},
		{&MalformedError{Ref: block.Ref{Kind: seal.KindDirent, Name: n}, Rule: RuleHash},
			"malformed directory: m/" + hex + " (dirent): rule Hash"},
		{&MalformedError{Ref: block.Ref{Kind: seal.KindIndirect, Name: n}, Rule: RuleGrid},
			"malformed directory: m/" + hex + " (indirect): rule Grid"},
		{&MalformedError{Rule: RuleVersion}, "the block has version 0, which this release of strata does not know"},
		{&MalformedError{Rule: RuleVersion, Version: 2}, "the block has version 2, which this release of strata does not know"},
		{&MalformedError{Ref: leaf, Rule: RuleVersion},
			"m/" + hex + " (dirent) has version 0, which this release of strata does not know"},
		{&MalformedError{Ref: leaf, Rule: RuleVersion, Version: 2},
			"m/" + hex + " (dirent) has version 2, which this release of strata does not know"},
		{&MalformedError{Ref: node, Rule: RuleVersion, Version: 255},
			"m/" + hex + " (indirect) has version 255, which this release of strata does not know"},
	} {
		if got := tc.err.Error(); got != tc.want {
			t.Errorf("Error() = %q, want %q (ADR 0066 §11, ADR 0064 §12, ADR 0067 §3)", got, tc.want)
		}
	}

	for rule := RuleLength; rule <= RuleRootInline; rule++ {
		want, version := ErrMalformed, uint8(0)
		if rule == RuleVersion {
			want, version = seal.ErrNewer, 2
		}
		for _, ref := range []block.Ref{{}, leaf, node} {
			err := &MalformedError{Ref: ref, Rule: rule, Version: version}
			if got := err.Unwrap(); got != want {
				t.Errorf("Unwrap() for the rule %v and the Ref %v = %v, want %v (ADR 0067 §12)", rule, ref, got, want)
			}
			if wrong := fakeSort(err, version); wrong != "" {
				t.Errorf("the error %v is wrong: %s (ADR 0067 §12)", err, wrong)
			}
		}
	}
}

// TestChangeLostError covers LostError of ADR 0066 §11: Unwrap gives Err, so that
// the error matches what the first lost block gave.
func TestChangeLostError(t *testing.T) {
	missing := &block.Error{Op: "fetch", Ref: block.Ref{Kind: seal.KindDirent, Name: rootNamed},
		Err: fmt.Errorf("%w: gone", block.ErrMissing)}
	for _, tc := range []struct {
		err     error
		matches error
	}{
		{missing, block.ErrMissing},
		{&MalformedError{Rule: RuleGrid}, ErrMalformed},
		{&MalformedError{Rule: RuleVersion, Version: 2}, seal.ErrNewer},
	} {
		for _, join := range []bool{false, true} {
			var err error = &LostError{Join: join, Ranges: []Range{Whole()}, Err: tc.err}
			if got := errors.Unwrap(err); got != tc.err {
				t.Errorf("Unwrap of a *LostError with Join %v = %v, want its Err %v (ADR 0066 §11)", join, got, tc.err)
			}
			if !errors.Is(err, tc.matches) {
				t.Errorf("a *LostError with the Err %v does not match %v (ADR 0066 §11)", tc.err, tc.matches)
			}
			if err.Error() == "" {
				t.Errorf("a *LostError with Join %v has no text", join)
			}
		}
	}
}

// TestChangeErrorTexts covers the errors of ADR 0066 §11.
func TestChangeErrorTexts(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
		want string
	}{
		{"ErrMalformed", ErrMalformed, "malformed directory"},
		{"ErrFull", ErrFull, "no room for another entry in the directory"},
		{"ErrTooDeep", ErrTooDeep, "the tree of the directory would be too deep"},
		{"ErrConflict", ErrConflict, "the directory does not hold what the change expects"},
		{"ErrMismatch", ErrMismatch, "the new directory does not match the change"},
		{"ErrInvalid", ErrInvalid, "invalid argument"},
	} {
		if got := tc.err.Error(); got != tc.want {
			t.Errorf("%s has the text %q, want %q (ADR 0066 §11)", tc.name, got, tc.want)
		}
	}
}

// TestChangeConstants covers the constants of ADR 0066 §11, and that the real
// limits are those of §2 and §1.
func TestChangeConstants(t *testing.T) {
	for _, tc := range []struct {
		name      string
		got, want uint64
	}{
		{"LeafBytes", LeafBytes, 65520},
		{"NodeMax", NodeMax, 1260},
		{"MaxDepth", MaxDepth, 3},
		{"InlineSize", InlineSize, 96},
		{"GroupMax", GroupMax, 128},
		{"MaxEntries", uint64(MaxEntries), 4294967295},
		{"MaxNumber", MaxNumber, 549755813887},
		{"LastCookie", LastCookie, 9223372036854775807},
	} {
		if tc.got != tc.want {
			t.Errorf("%s = %d, want %d (ADR 0066 §11)", tc.name, tc.got, tc.want)
		}
	}
	if got, want := realLimits(), (limits{leaf: 65520, node: 1260, group: 128}); got != want {
		t.Errorf("the real limits are %+v, want %+v (ADR 0066 §12)", got, want)
	}
}

// changeBlocks is a tree.Blocks that no test calls.
type changeBlocks struct{}

func (changeBlocks) Name(seal.Kind, []byte) (block.Ref, error) {
	return block.Ref{}, errors.New("a test of New called Name")
}

func (changeBlocks) Fetch(context.Context, block.Ref) ([]byte, error) {
	return nil, errors.New("a test of New called Fetch")
}

// changeHasher is a Hasher that no test calls.
type changeHasher struct{}

func (changeHasher) DirHash(string) uint64 {
	return 1
}

// TestChangeNew covers New of ADR 0066 §11: ErrInvalid for a nil argument.
func TestChangeNew(t *testing.T) {
	if d, err := New(nil, changeHasher{}); d != nil || err != ErrInvalid {
		t.Errorf("New without Blocks = %v, %v, want nil and ErrInvalid (ADR 0066 §11)", d, err)
	}
	if d, err := New(changeBlocks{}, nil); d != nil || err != ErrInvalid {
		t.Errorf("New without a Hasher = %v, %v, want nil and ErrInvalid (ADR 0066 §11)", d, err)
	}
	if d, err := New(nil, nil); d != nil || err != ErrInvalid {
		t.Errorf("New without both = %v, %v, want nil and ErrInvalid (ADR 0066 §11)", d, err)
	}
	if d, err := New(changeBlocks{}, changeHasher{}); d == nil || err != nil {
		t.Errorf("New with both = %v, %v, want a *Dirs and nil (ADR 0066 §11)", d, err)
	}
}
