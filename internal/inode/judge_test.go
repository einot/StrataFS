package inode_test

// Tests 2, 3 and 4 of ADR 0065 §15: what Judge says of a record. Also the names
// of the states and the rules, and what a RecordError wraps (§12).

import (
	"bytes"
	"errors"
	"fmt"
	"math"
	"testing"

	"strata/internal/dir"
	"strata/internal/inode"
	"strata/internal/tree"
)

// wantDamaged checks that Judge finds damage, by this rule and in this number,
// and returns the error, or nil if there is none of the right type.
func wantDamaged(t *testing.T, c inode.Codec, what string, n inode.Number, raw inode.Raw, rule inode.Rule) *inode.RecordError {
	t.Helper()
	given := raw
	state, _, err := c.Judge(n, &given)
	var re *inode.RecordError
	if state != inode.StateDamaged || !errors.As(err, &re) {
		t.Errorf("%s: Judge as record %d = %v, %v, want Damaged and a *RecordError with rule %v (ADR 0065 §2)", what, n, state,
			err, rule)
		return nil
	}
	if re.Rule != rule || re.Number != n {
		t.Errorf("%s: Judge as record %d blames rule %v of record %d, want rule %v of record %d (ADR 0065 §2)", what, n, re.Rule,
			re.Number, rule, n)
	}
	if !errors.Is(err, inode.ErrDamaged) {
		t.Errorf("%s: the error %v does not match ErrDamaged, want every *RecordError to wrap it (ADR 0065 §12)", what, err)
	}
	usedIsSize := bytes.Equal(raw[offSize:offSize+8], raw[offUsed:offUsed+8])
	switch {
	case re.Rule == inode.RuleTree:
		if re.Err == nil {
			t.Errorf("%s: Err of the *RecordError with rule Tree is nil, want the error of tree.CheckRoot (ADR 0065 §12)", what)
		}
	case re.Rule == inode.RuleDirectory && usedIsSize:
		if !errors.Is(re.Err, dir.ErrMalformed) {
			t.Errorf("%s: Err of the *RecordError with rule Directory is %v, want the error of dir.CheckRoot, which matches dir.ErrMalformed (ADR 0065 §12, ADR 0066 §11)",
				what, re.Err)
		}
	case re.Rule == inode.RuleDirectory:
		if re.Err != nil {
			t.Errorf("%s: Err of the *RecordError with rule Directory is %v, want nil for a used that is not the size (ADR 0065 §12, ADR 0066 §11)",
				what, re.Err)
		}
	default:
		if re.Err != nil {
			t.Errorf("%s: Err of the *RecordError with rule %v is %v, want nil for a rule without a CheckRoot (ADR 0065 §12, ADR 0066 §11)",
				what, re.Rule, re.Err)
		}
	}
	if given != raw {
		t.Errorf("%s: Judge as record %d changed the bytes: %s", what, n, diff(given, raw))
	}
	return re
}

// TestJudgeFree covers test 2 of ADR 0065 §15.
func TestJudgeFree(t *testing.T) {
	c := newCodec(t)
	for _, n := range []inode.Number{0, 1, 2, inode.MaxNumber} {
		var raw inode.Raw
		if state, _, err := c.Judge(n, &raw); state != inode.StateFree || err != nil {
			t.Errorf("Judge of 256 zero bytes as record %d = %v, %v, want Free, nil (ADR 0065 §2)", n, state, err)
		}
	}
}

// TestJudgeAboveTheLargestNumber covers the comment on Judge in ADR 0065 §12.
func TestJudgeAboveTheLargestNumber(t *testing.T) {
	c := newCodec(t)
	for _, n := range []inode.Number{inode.MaxNumber + 1, 1 << 56, math.MaxUint64} {
		for _, tc := range []struct {
			what string
			raw  inode.Raw
		}{
			{"a free record", inode.Raw{}},
			{"a used record", vectorR2().raw},
			{"a damaged record", with(vectorR2().raw, set(offGeneration, 8, 0))},
		} {
			state, _, err := c.Judge(n, &tc.raw)
			if state != 0 || !errors.Is(err, inode.ErrInvalid) || errors.Is(err, inode.ErrDamaged) {
				t.Errorf("%s: Judge as record %d = %v, %v, want the zero State and ErrInvalid (ADR 0065 §12)", tc.what, n, state, err)
			}
		}
	}
}

// aRoot is the edit that puts in a size, a used and a depth, and a root of
// 32 bytes of name.
func aRoot(size, used, depth uint64, name byte) edit {
	return func(r *inode.Raw) {
		set(offSize, 8, size)(r)
		set(offUsed, 8, used)(r)
		set(offDepth, 2, depth)(r)
		fill(offRoot, 32, name)(r)
	}
}

// TestJudgeAcceptsTheLimits covers the sound side of the limits in the rules of
// ADR 0065 §2.
func TestJudgeAcceptsTheLimits(t *testing.T) {
	c := newCodec(t)
	dir, file, empty, link := vectorR1(), vectorR2(), emptyFile(), vectorR4()
	noInline := fill(offInline, 108, 0)
	for _, tc := range []struct {
		what string
		n    inode.Number
		raw  inode.Raw
	}{
		{"an empty file without a verifier", 2, empty.raw},
		{"a file as record 2^39 - 1", inode.MaxNumber, file.raw},
		{"a file of mode 0", 700, with(file.raw, set(offMode, 2, 0))},
		{"a file of mode 07777", 700, with(file.raw, set(offMode, 2, 0o7777))},
		{"a file with 2^32 - 1 links", 700, with(file.raw, set(offNLink, 4, math.MaxUint32))},
		{"a file of change 1", 700, with(file.raw, set(offChange, 8, 1))},
		{"a file of change 2^63 - 1", 700, with(file.raw, set(offChange, 8, math.MaxInt64))},
		{"a file of the largest size", 700, with(file.raw, aRoot(maxData, maxData, 3, 0xff))},
		{"a file that is a hole of the largest size", 700, with(file.raw, aRoot(maxData, 0, 0, 0))},
		{"a file of one chunk", 700, with(file.raw, aRoot(1_048_576, 1_048_576, 0, 0xff))},
		{"an inline file of one zero byte", 700, with(file.raw, aRoot(1, 1, 0, 0))},
		{"an inline file of 108 bytes", 700, with(file.raw, aRoot(108, 108, 0, 0), fill(offInline, 108, 0xff))},
		{"a verifier of 8 bytes 0xff", 2, with(empty.raw, fill(offInline, 8, 0xff), set(offMark, 1, 1))},
		{"a symlink of 1 byte", 3, with(link.raw, noInline, aRoot(1, 1, 0, 0), set(offInline, 1, 'a'))},
		{"a symlink of 108 bytes", 3, with(link.raw, aRoot(108, 108, 0, 0), fill(offInline, 108, 'a'))},
		{"a symlink of 109 bytes in a chunk", 3, with(link.raw, noInline, aRoot(109, 109, 0, 0xff))},
		{"a symlink of 109 NUL bytes", 3, with(link.raw, noInline, aRoot(109, 0, 0, 0))},
		{"a symlink of 4096 bytes", 3, with(link.raw, noInline, aRoot(4096, 4096, 0, 0xff))},
		{"a directory that is not the root", 5, dir.raw},
		{"a directory whose parent is 2^39 - 1", 5, with(dir.raw, set(offInline, 8, uint64(inode.MaxNumber)))},
		{"a directory with 2^32 - 1 links", 5, with(dir.raw, set(offNLink, 4, math.MaxUint32))},
	} {
		raw := tc.raw
		state, record, err := c.Judge(tc.n, &raw)
		if state != inode.StateUsed || err != nil {
			t.Errorf("%s: Judge as record %d = %v, %v, want Used, nil (ADR 0065 §2)", tc.what, tc.n, state, err)
			continue
		}
		wantBothWays(t, c, tc.what, tc.n, tc.raw, record)
	}
}

// faultCase is a sound record with one fault.
type faultCase struct {
	what string
	n    inode.Number
	raw  inode.Raw
	rule inode.Rule
}

// TestJudgeRules covers test 3 of ADR 0065 §15: one fault, and its rule.
func TestJudgeRules(t *testing.T) {
	c := newCodec(t)
	dir, file, verf, empty, link := vectorR1(), vectorR2(), vectorR3(), emptyFile(), vectorR4()
	noInline := fill(offInline, 108, 0)
	parent := func(n inode.Number) edit { return set(offInline, 8, uint64(n)) }

	cases := []faultCase{
		{"a file as record 0", 0, file.raw, inode.RuleZero},
		{"a directory as record 0", 0, dir.raw, inode.RuleZero},
		{"a symlink as record 0", 0, link.raw, inode.RuleZero},

		{"a file of type 0", 700, with(file.raw, set(offType, 2, 0)), inode.RuleType},
		{"a directory of type 0", 1, with(dir.raw, set(offType, 2, 0)), inode.RuleType},
		{"a file of the type of the inode file", 700, with(file.raw, set(offType, 2, 0x0100)), inode.RuleType},

		{"a file as record 1", 1, file.raw, inode.RuleRoot},
		{"an empty file as record 1", 1, empty.raw, inode.RuleRoot},
		{"a symlink as record 1", 1, link.raw, inode.RuleRoot},

		{"a file of generation 0", 700, with(file.raw, set(offGeneration, 8, 0)), inode.RuleGeneration},
		{"a directory of generation 0", 1, with(dir.raw, set(offGeneration, 8, 0)), inode.RuleGeneration},
		{"a symlink of generation 0", 3, with(link.raw, set(offGeneration, 8, 0)), inode.RuleGeneration},

		{"a file of mode 010000", 700, with(file.raw, set(offMode, 2, 0o10000)), inode.RuleMode},
		{"a directory of mode 0xffff", 1, with(dir.raw, set(offMode, 2, 0xffff)), inode.RuleMode},
		{"a symlink of mode 010000", 3, with(link.raw, set(offMode, 2, 0o10000)), inode.RuleMode},

		{"a file with 0 links", 700, with(file.raw, set(offNLink, 4, 0)), inode.RuleNLink},
		{"a symlink with 0 links", 3, with(link.raw, set(offNLink, 4, 0)), inode.RuleNLink},
		{"a directory with 0 links", 5, with(dir.raw, set(offNLink, 4, 0)), inode.RuleNLink},
		{"a directory with 1 link", 5, with(dir.raw, set(offNLink, 4, 1)), inode.RuleNLink},
		{"the root directory with 1 link", 1, with(dir.raw, set(offNLink, 4, 1)), inode.RuleNLink},

		{"a file of change 0", 700, with(file.raw, set(offChange, 8, 0)), inode.RuleChange},
		{"a file of change 2^63", 700, with(file.raw, set(offChange, 8, 1<<63)), inode.RuleChange},
		{"a file of change 2^64 - 1", 700, with(file.raw, set(offChange, 8, math.MaxUint64)), inode.RuleChange},
		{"a directory of change 0", 1, with(dir.raw, set(offChange, 8, 0)), inode.RuleChange},
		{"a symlink of change 0", 3, with(link.raw, set(offChange, 8, 0)), inode.RuleChange},

		{"a file with a flag", 700, with(file.raw, set(offFlags, 2, 1)), inode.RuleReserved},
		{"a file with attributes", 700, with(file.raw, fill(offAttrs, 32, 0xff)), inode.RuleReserved},

		{"a verifier with a mark of 2", 2, with(verf.raw, set(offMark, 1, 2)), inode.RuleVerifier},
		{"a verifier with a mark of 255", 2, with(verf.raw, set(offMark, 1, 255)), inode.RuleVerifier},
		{"a verifier without its mark", 2, with(verf.raw, set(offMark, 1, 0)), inode.RuleVerifier},
		{"byte 0 of inline without the mark", 2, with(empty.raw, set(offInline, 1, 1)), inode.RuleVerifier},
		{"byte 7 of inline without the mark", 2, with(empty.raw, set(offInline+7, 1, 1)), inode.RuleVerifier},
		{"byte 9 of inline beside a verifier", 2, with(verf.raw, set(offInline+9, 1, 1)), inode.RuleVerifier},
		{"byte 107 of inline beside a verifier", 2, with(verf.raw, set(offInline+107, 1, 1)), inode.RuleVerifier},
		{"byte 9 of inline in an empty file", 2, with(empty.raw, set(offInline+9, 1, 1)), inode.RuleVerifier},
		{"byte 107 of inline in an empty file", 2, with(empty.raw, set(offInline+107, 1, 1)), inode.RuleVerifier},

		{"a symlink of 0 bytes", 3, with(link.raw, noInline, aRoot(0, 0, 0, 0)), inode.RuleTarget},
		{"a symlink of 4097 bytes", 3, with(link.raw, noInline, aRoot(4097, 4097, 0, 0xff)), inode.RuleTarget},
		{"a symlink of 4097 NUL bytes", 3, with(link.raw, noInline, aRoot(4097, 0, 0, 0)), inode.RuleTarget},
		{"a symlink of 4096 bytes and depth 1", 3, with(link.raw, noInline, aRoot(4096, 4096, 1, 0xff)), inode.RuleTarget},

		{"a directory of parent 0", 5, with(dir.raw, parent(0)), inode.RuleParent},
		{"a directory of parent 2^39", 5, with(dir.raw, parent(inode.MaxNumber+1)), inode.RuleParent},
		{"a directory of parent 2^64 - 1", 5, with(dir.raw, parent(math.MaxUint64)), inode.RuleParent},
		{"a directory that is its own parent", 5, with(dir.raw, parent(5)), inode.RuleParent},
		{"directory 2^39 - 1 as its own parent", inode.MaxNumber, with(dir.raw, parent(inode.MaxNumber)), inode.RuleParent},
		{"the root directory of parent 0", 1, with(dir.raw, parent(0)), inode.RuleParent},
		{"the root directory of parent 2", 1, with(dir.raw, parent(2)), inode.RuleParent},

		{"a directory of size 1", 5, with(dir.raw, set(offSize, 8, 1)), inode.RuleDirectory},
		{"a directory of used 1", 5, with(dir.raw, set(offUsed, 8, 1)), inode.RuleDirectory},
		{"a directory of depth 1", 5, with(dir.raw, set(offDepth, 2, 1)), inode.RuleDirectory},
		{"a directory with a root", 5, with(dir.raw, fill(offRoot, 32, 0xff)), inode.RuleDirectory},
		{"a directory with byte 8 of inline", 5, with(dir.raw, set(offInline+8, 1, 1)), inode.RuleDirectory},
		{"a directory with byte 107 of inline", 1, with(dir.raw, set(offInline+107, 1, 1)), inode.RuleDirectory},
	}
	for _, tc := range cases {
		t.Run(tc.what, func(t *testing.T) {
			wantDamaged(t, c, tc.what, tc.n, tc.raw, tc.rule)
		})
	}
}

// TestJudgeRuleTree covers test 3 of ADR 0065 §15 for RuleTree: the error of
// CheckRoot comes through the *RecordError, with the rule of ADR 0064 §8.
func TestJudgeRuleTree(t *testing.T) {
	c := newCodec(t)
	file, empty, link := vectorR2(), emptyFile(), vectorR4()
	for _, tc := range []struct {
		what string
		n    inode.Number
		raw  inode.Raw
		rule tree.Rule
	}{
		{"a file above the largest size", 700, with(file.raw, set(offSize, 8, maxData+1)), tree.RuleRootSize},
		{"a file of depth 4", 700, with(file.raw, set(offDepth, 2, 4)), tree.RuleRootDepth},
		{"an inline file with a root", 700, with(file.raw, aRoot(10, 10, 0, 0xff)), tree.RuleRootShape},
		{"a file of depth 1 without a root", 700, with(file.raw, fill(offRoot, 32, 0)), tree.RuleRootShape},
		{"a tree of used 0", 700, with(file.raw, set(offUsed, 8, 0)), tree.RuleRootUsed},
		{"a tree of used above its size", 700, with(file.raw, set(offUsed, 8, 5_000_001)), tree.RuleRootUsed},
		{"a tree with byte 0 of inline", 700, with(file.raw, set(offInline, 1, 1)), tree.RuleRootInline},
		{"a tree with byte 107 of inline", 700, with(file.raw, set(offInline+107, 1, 1)), tree.RuleRootInline},
		{"an inline file with a byte after its end", 700, with(file.raw, aRoot(10, 10, 0, 0), set(offInline+10, 1, 1)),
			tree.RuleRootInline},
		{"an empty file of depth 1", 2, with(empty.raw, set(offDepth, 2, 1)), tree.RuleRootShape},
		{"an empty file with a root", 2, with(empty.raw, fill(offRoot, 32, 0xff)), tree.RuleRootShape},
		{"an empty file of used 1", 2, with(empty.raw, set(offUsed, 8, 1)), tree.RuleRootUsed},
		{"an empty file with a verifier and used 1", 2, with(vectorR3().raw, set(offUsed, 8, 1)), tree.RuleRootUsed},
		{"a symlink of depth 4", 3, with(link.raw, set(offDepth, 2, 4)), tree.RuleRootDepth},
		{"a symlink of a wrong used", 3, with(link.raw, set(offUsed, 8, 9)), tree.RuleRootUsed},
		{"a symlink with a byte after its end", 3, with(link.raw, set(offInline+10, 1, 1)), tree.RuleRootInline},
		{"a symlink of size 0 that keeps its inline", 3, with(link.raw, aRoot(0, 0, 0, 0)), tree.RuleRootInline},
		{"a symlink of size 0 with a verifier", 3, with(link.raw, aRoot(0, 0, 0, 0), fill(offInline, 10, 0), set(offMark, 1, 1)),
			tree.RuleRootInline},
	} {
		t.Run(tc.what, func(t *testing.T) {
			re := wantDamaged(t, c, tc.what, tc.n, tc.raw, inode.RuleTree)
			if re == nil {
				return
			}
			var me *tree.MalformedError
			if !errors.As(error(re), &me) || me.Rule != tc.rule {
				t.Errorf("%s: errors.As of %v to a *tree.MalformedError gives %v, want one with rule %v (ADR 0065 §12, ADR 0064 §8)",
					tc.what, re, me, tc.rule)
			}
			if !errors.Is(re, tree.ErrMalformed) {
				t.Errorf("%s: %v does not match tree.ErrMalformed, want the error of CheckRoot to come through (ADR 0065 §12)", tc.what, re)
			}
		})
	}
}

// TestJudgeSingleBytes covers the rules Zero, Type and Directory of ADR 0065 §2
// for every byte that they look at.
func TestJudgeSingleBytes(t *testing.T) {
	c := newCodec(t)
	for i := range inode.Size {
		var raw inode.Raw
		raw[i] = 1
		what := fmt.Sprintf("zeros with byte %d set", i)
		wantDamaged(t, c, what, 0, raw, inode.RuleZero)
		// Byte 9 makes it a regular file, whose generation is then the first fault.
		rule := inode.RuleType
		if i == offType+1 {
			rule = inode.RuleGeneration
		}
		wantDamaged(t, c, what, 2, raw, rule)
	}

	dir := vectorR1()
	inField := func(i, off, size int) bool { return i >= off && i < off+size }
	for i := range inode.Size {
		if !inField(i, offSize, 16) && !inField(i, offDepth, 2) && !inField(i, offRoot, 32) && !inField(i, offInline+8, 100) {
			continue
		}
		for bit := range 8 {
			raw := dir.raw
			raw[i] ^= 1 << bit
			what := fmt.Sprintf("a directory with bit %d of byte %d set", bit, i)
			wantDamaged(t, c, what, 1, raw, inode.RuleDirectory)
			wantDamaged(t, c, what, 5, raw, inode.RuleDirectory)
		}
	}
}

// TestJudgeEveryTypeAndMode covers the rules Type and Mode of ADR 0065 §2 for
// each value of the two fields.
func TestJudgeEveryTypeAndMode(t *testing.T) {
	c := newCodec(t)
	file := vectorR2()
	for v := range 1 << 16 {
		if v != 1 && v != 2 && v != 5 {
			wantDamaged(t, c, fmt.Sprintf("a type of %d", v), 700, with(file.raw, set(offType, 2, uint64(v))), inode.RuleType)
		}
		what, raw := fmt.Sprintf("a mode of %#o", v), with(file.raw, set(offMode, 2, uint64(v)))
		if v > 0o7777 {
			wantDamaged(t, c, what, 700, raw, inode.RuleMode)
		} else {
			record := file.record
			record.Mode = uint32(v)
			wantUsed(t, c, what, 700, raw, record)
		}
		if t.Failed() {
			return
		}
	}
}

// TestJudgeNamesTheFirstFault covers test 3 of ADR 0065 §15 for two faults. Each
// row first shows that each fault alone gives its own rule. A rule that depends
// on the number has another number for the other fault.
func TestJudgeNamesTheFirstFault(t *testing.T) {
	c := newCodec(t)
	dir, file, empty, link := vectorR1().raw, vectorR2().raw, emptyFile().raw, vectorR4().raw
	none := func(*inode.Raw) {}
	gen0 := set(offGeneration, 8, 0)
	type3 := set(offType, 2, 3)
	mode := set(offMode, 2, 0o10000)
	nlink0 := set(offNLink, 4, 0)
	change0 := set(offChange, 8, 0)
	flag := set(offFlags, 2, 1)
	attrs := set(offAttrs+31, 1, 1)
	depth4 := set(offDepth, 2, 4)
	used1 := set(offUsed, 8, 1)
	mark2 := set(offMark, 1, 2)
	parent0 := set(offInline, 8, 0)
	size1 := set(offSize, 8, 1)
	long := func(r *inode.Raw) {
		fill(offInline, 108, 0)(r)
		aRoot(4097, 4097, 0, 0xff)(r)
	}
	noTarget := func(r *inode.Raw) {
		fill(offInline, 108, 0)(r)
		aRoot(0, 0, 0, 0)(r)
	}

	for _, tc := range []struct {
		base               inode.Raw
		n, nFirst, nSecond inode.Number
		first              edit
		firstRule          inode.Rule
		second             edit
		secondRule         inode.Rule
	}{
		{file, 0, 0, 700, none, inode.RuleZero, type3, inode.RuleType},
		{file, 1, 700, 1, type3, inode.RuleType, none, inode.RuleRoot},
		{file, 1, 1, 700, none, inode.RuleRoot, gen0, inode.RuleGeneration},
		{file, 700, 700, 700, gen0, inode.RuleGeneration, mode, inode.RuleMode},
		{file, 700, 700, 700, mode, inode.RuleMode, nlink0, inode.RuleNLink},
		{file, 700, 700, 700, nlink0, inode.RuleNLink, change0, inode.RuleChange},
		{file, 700, 700, 700, change0, inode.RuleChange, flag, inode.RuleReserved},
		{file, 700, 700, 700, change0, inode.RuleChange, attrs, inode.RuleReserved},
		{file, 700, 700, 700, flag, inode.RuleReserved, depth4, inode.RuleTree},
		{file, 700, 700, 700, attrs, inode.RuleReserved, depth4, inode.RuleTree},
		{empty, 2, 2, 2, used1, inode.RuleTree, mark2, inode.RuleVerifier},

		// No record breaks Verifier and Target, or Target and Parent. These are the
		// neighbours among the rules for one type.
		{empty, 2, 2, 2, flag, inode.RuleReserved, mark2, inode.RuleVerifier},
		{link, 3, 3, 3, flag, inode.RuleReserved, long, inode.RuleTarget},
		{link, 3, 3, 3, depth4, inode.RuleTree, long, inode.RuleTarget},
		{link, 3, 3, 3, used1, inode.RuleTree, noTarget, inode.RuleTarget},
		{dir, 5, 5, 5, flag, inode.RuleReserved, parent0, inode.RuleParent},
		{dir, 5, 5, 5, parent0, inode.RuleParent, size1, inode.RuleDirectory},
		{dir, 1, 1, 1, parent0, inode.RuleParent, size1, inode.RuleDirectory},
	} {
		what := fmt.Sprintf("%v and %v in record %d", tc.firstRule, tc.secondRule, tc.n)
		t.Run(what, func(t *testing.T) {
			wantDamaged(t, c, what+", the first alone", tc.nFirst, with(tc.base, tc.first), tc.firstRule)
			wantDamaged(t, c, what+", the second alone", tc.nSecond, with(tc.base, tc.second), tc.secondRule)
			wantDamaged(t, c, what+", both", tc.n, with(tc.base, tc.second, tc.first), tc.firstRule)
		})
	}
}

// TestJudgeSingleBits covers test 4 of ADR 0065 §15. No valid type has one of
// the bits 3 to 15, no valid mode one of 12 to 15, and no valid depth one of 2
// to 15. No bit of flags and attrs can be set. flags has the bits 0 to 11 of its two
// bytes. The bits 12 to 15 are the version of the record (ADR 0067 §3), which
// TestBitsOfVersionAndFlags covers.
func TestJudgeSingleBits(t *testing.T) {
	c := newCodec(t)
	for _, v := range append(vectors(), emptyFile()) {
		depthRule := inode.RuleTree
		if v.number == 1 {
			depthRule = inode.RuleDirectory
		}
		for _, f := range []struct {
			what  string
			off   int
			first int
			last  int
			rule  inode.Rule
		}{
			{"type", offType, 3, 15, inode.RuleType},
			{"mode", offMode, 12, 15, inode.RuleMode},
			{"depth", offDepth, 2, 15, depthRule},
			{"flags", offFlags, 0, 11, inode.RuleReserved},
		} {
			for bit := f.first; bit <= f.last; bit++ {
				raw := v.raw
				raw[f.off+1-bit/8] ^= 1 << (bit % 8)
				wantDamaged(t, c, fmt.Sprintf("%s, with bit %d of %s set", v.what, bit, f.what), v.number, raw, f.rule)
			}
		}
		for i := range 32 {
			for bit := range 8 {
				raw := v.raw
				raw[offAttrs+i] ^= 1 << bit
				wantDamaged(t, c, fmt.Sprintf("%s, with bit %d of byte %d of attrs set", v.what, bit, i), v.number, raw,
					inode.RuleReserved)
			}
		}
	}
}

// TestStateString covers State.String of ADR 0065 §12, and StateNewer of ADR 0067
// §12, whose value is 4.
func TestStateString(t *testing.T) {
	for _, tc := range []struct {
		state inode.State
		want  string
	}{
		{inode.StateFree, "Free"},
		{inode.StateUsed, "Used"},
		{inode.StateDamaged, "Damaged"},
		{inode.StateNewer, "Newer"},
		{0, "State(0)"},
		{4, "Newer"},
		{5, "State(5)"},
		{255, "State(255)"},
	} {
		if got := tc.state.String(); got != tc.want {
			t.Errorf("String of State %d = %q, want %q (ADR 0065 §12)", uint8(tc.state), got, tc.want)
		}
	}
}

// TestRuleString covers Rule.String of ADR 0065 §12.
func TestRuleString(t *testing.T) {
	for _, tc := range []struct {
		rule inode.Rule
		want string
	}{
		{inode.RuleZero, "Zero"},
		{inode.RuleType, "Type"},
		{inode.RuleRoot, "Root"},
		{inode.RuleGeneration, "Generation"},
		{inode.RuleMode, "Mode"},
		{inode.RuleNLink, "NLink"},
		{inode.RuleChange, "Change"},
		{inode.RuleReserved, "Reserved"},
		{inode.RuleTree, "Tree"},
		{inode.RuleVerifier, "Verifier"},
		{inode.RuleTarget, "Target"},
		{inode.RuleParent, "Parent"},
		{inode.RuleDirectory, "Directory"},
		{inode.RuleFileType, "FileType"},
		{inode.RuleFileZero, "FileZero"},
		{inode.RuleFileSize, "FileSize"},
		{inode.RuleFileTree, "FileTree"},
		{inode.RuleFileInodes, "FileInodes"},
		{inode.RuleFileBytes, "FileBytes"},
		{0, "Rule(0)"},
		{20, "Rule(20)"},
		{255, "Rule(255)"},
	} {
		if got := tc.rule.String(); got != tc.want {
			t.Errorf("String of Rule %d = %q, want %q (ADR 0065 §12)", uint8(tc.rule), got, tc.want)
		}
	}
}

// TestRecordError covers ADR 0065 §12: every *RecordError wraps ErrDamaged, and
// Err too if there is one.
func TestRecordError(t *testing.T) {
	inner := errors.New("the inner error")
	for _, tc := range []struct {
		what string
		err  *inode.RecordError
	}{
		{"without Err", &inode.RecordError{Number: 5, Rule: inode.RuleMode}},
		{"with Err", &inode.RecordError{Number: 5, Rule: inode.RuleTree, Err: inner}},
	} {
		if !errors.Is(tc.err, inode.ErrDamaged) {
			t.Errorf("a *RecordError %s, %q, does not match ErrDamaged, want it to (ADR 0065 §12)", tc.what, tc.err.Error())
		}
		if got, want := errors.Is(tc.err, inner), tc.err.Err != nil; got != want {
			t.Errorf("a *RecordError %s, %q, matches the inner error: %v, want %v (ADR 0065 §12)", tc.what, tc.err.Error(), got, want)
		}
		if errors.Is(tc.err, inode.ErrInvalid) {
			t.Errorf("a *RecordError %s, %q, matches ErrInvalid, want damage only (ADR 0065 §12)", tc.what, tc.err.Error())
		}
	}
}
