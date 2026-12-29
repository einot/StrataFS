package bucketfs

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"slices"
	"strings"
	"testing"
)

// The tests in this file hold ADR 0069 §21: every decision about permission is
// made in internal/policy, and none in this package. They parse the source of
// the package and look at the syntax alone, without type information.

// testPolicySourceText is the text of each rule of ADR 0069 §21, by number.
var testPolicySourceText = map[int]string{
	1: "no file names vfs.ErrAcces or vfs.ErrPerm",
	2: "no file has a selector GIDs",
	3: "no comparison has a selector UID, GID or Mode in an operand, unless the other operand is nil",
	4: "no tag of a switch, and no case of a switch with a tag, has a selector UID, GID or Mode",
	5: "no argument of a call has a selector UID, GID or Mode outside a policy.Request, a policy.Object or a function literal",
	6: "the receiver of Check and the first argument of policy.AccessBits are policy.Unix()",
	7: "no index has a selector UID, GID or Mode",
}

// testPolicySourceBreak is one place that breaks a rule.
type testPolicySourceBreak struct {
	pos  token.Position
	rule int
}

// testPolicySourceBreaks returns each place in f that breaks a rule of
// ADR 0069 §21. A place that breaks one rule in two ways is returned once.
func testPolicySourceBreaks(fset *token.FileSet, f *ast.File) []testPolicySourceBreak {
	var breaks []testPolicySourceBreak
	report := func(rule int, pos token.Pos) {
		b := testPolicySourceBreak{pos: fset.Position(pos), rule: rule}
		if !slices.Contains(breaks, b) {
			breaks = append(breaks, b)
		}
	}
	// judge reports the first owner or mode selector in e, if there is one.
	judge := func(rule int, e ast.Expr) {
		if sel := testPolicySourceFind(e, rule == 5); sel != nil {
			report(rule, sel.Pos())
		}
	}

	ast.Inspect(f, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.Ident:
			if n.Name == "ErrAcces" || n.Name == "ErrPerm" {
				report(1, n.Pos())
			}
		case *ast.SelectorExpr:
			if n.Sel.Name == "GIDs" {
				report(2, n.Sel.Pos())
			}
		case *ast.BinaryExpr:
			switch n.Op {
			case token.EQL, token.NEQ, token.LSS, token.LEQ, token.GTR, token.GEQ:
				if !testPolicySourceIsNil(n.X) && !testPolicySourceIsNil(n.Y) {
					judge(3, n.X)
					judge(3, n.Y)
				}
			}
		case *ast.SwitchStmt:
			if n.Tag == nil {
				break
			}
			judge(4, n.Tag)
			for _, stmt := range n.Body.List {
				if clause, ok := stmt.(*ast.CaseClause); ok {
					for _, e := range clause.List {
						judge(4, e)
					}
				}
			}
		case *ast.CallExpr:
			for _, arg := range n.Args {
				judge(5, arg)
			}
			fun, ok := ast.Unparen(n.Fun).(*ast.SelectorExpr)
			if !ok {
				break
			}
			if fun.Sel.Name == "Check" && !testPolicySourceIsUnix(fun.X) {
				report(6, fun.Sel.Pos())
			}
			if testPolicySourceIsPolicy(fun, "AccessBits") &&
				(len(n.Args) == 0 || !testPolicySourceIsUnix(n.Args[0])) {
				report(6, fun.Sel.Pos())
			}
		case *ast.IndexExpr:
			judge(7, n.Index)
		}
		return true
	})
	return breaks
}

// testPolicySourceFind returns the name in the first selector UID, GID or Mode
// at any depth of e, or nil. With argument set, it leaves out what rule 5
// leaves out: a literal of policy.Request or policy.Object, and a function
// literal.
func testPolicySourceFind(e ast.Expr, argument bool) *ast.Ident {
	var found *ast.Ident
	ast.Inspect(e, func(n ast.Node) bool {
		if found != nil {
			return false
		}
		switch n := n.(type) {
		case *ast.FuncLit:
			return !argument
		case *ast.CompositeLit:
			ask := testPolicySourceIsPolicy(n.Type, "Request") || testPolicySourceIsPolicy(n.Type, "Object")
			return !argument || !ask
		case *ast.SelectorExpr:
			switch n.Sel.Name {
			case "UID", "GID", "Mode":
				found = n.Sel
				return false
			}
		}
		return true
	})
	return found
}

// testPolicySourceIsNil reports whether e is the bare nil.
func testPolicySourceIsNil(e ast.Expr) bool {
	id, ok := e.(*ast.Ident)
	return ok && id.Name == "nil"
}

// testPolicySourceIsPolicy reports whether e is written policy.name.
func testPolicySourceIsPolicy(e ast.Expr, name string) bool {
	sel, ok := e.(*ast.SelectorExpr)
	if !ok || sel.Sel.Name != name {
		return false
	}
	pkg, ok := sel.X.(*ast.Ident)
	return ok && pkg.Name == "policy"
}

// testPolicySourceIsUnix reports whether e is written policy.Unix().
func testPolicySourceIsUnix(e ast.Expr) bool {
	call, ok := e.(*ast.CallExpr)
	return ok && len(call.Args) == 0 && testPolicySourceIsPolicy(call.Fun, "Unix")
}

// TestPolicySourceRules runs the check over small sources and compares the set
// of rules that each breaks (ADR 0069 §21). It shows that TestPolicySource can
// fail, and that it lets the permitted forms through.
func TestPolicySourceRules(t *testing.T) {
	for _, tc := range []struct {
		source string
		want   []int
	}{
		{`if o.record.Mode&0o200 == 0 { return vfs.ErrROFS }`, []int{3}},
		{`isOwner := c.UID == o.record.UID`, []int{3}},
		{`switch c.UID { case 0: }`, []int{4}},
		{`switch id { case o.record.GID: }`, []int{4}},
		{`switch { case o.record.Mode&1 != 0: }`, []int{3}},
		{`if slices.Contains(c.GIDs, id) { return nil }`, []int{2}},
		{`if mayWrite(o.record.Mode) { return nil }`, []int{5}},
		{`if mayAct(who{id: c.UID, owner: o.record.UID}) { return nil }`, []int{5}},
		{`if writable[o.record.Mode] { return nil }`, []int{7}},
		{`return vfs.ErrAcces`, []int{1}},
		{`return vfs.ErrPerm`, []int{1}},
		{`err := policy.Windows().Check(ask)`, []int{6}},
		{`n := policy.AccessBits(p, c, obj, want, true)`, []int{6}},
		{`n := policy.AccessBits(policy.Unix(), c, obj, want, true)`, nil},
		{`if sa.Mode != nil { r.Mode = *sa.Mode & modeBits }`, nil},
		{`r.UID, r.GID = own.UID, own.GID`, nil},
		{`if sa.UID != nil && policy.Unix().Check(policy.Request{Op: policy.OpChown, UID: *sa.UID}) == nil { uid = *sa.UID }`, nil},
		{`asks = append(asks, policy.Request{Op: policy.OpChgrp, GID: *sa.GID})`, nil},
		{`r.UID, r.GID = ownersOfNew(c, sa, policy.Object{Mode: r.Mode, UID: c.UID, GID: c.GID})`, nil},
		{`ask(policy.Request{Object: objectOf(o.record.Mode)})`, []int{5}},
		{`f.change(func() { r.Mode = *sa.Mode })`, nil},
		{`f.change(func() { if r.Mode == 0 { return } })`, []int{3}},
	} {
		t.Run(tc.source, func(t *testing.T) {
			fset := token.NewFileSet()
			file := "package bucketfs\n\nfunc small() {\n" + tc.source + "\n}\n"
			f, err := parser.ParseFile(fset, "small.go", file, parser.SkipObjectResolution)
			if err != nil {
				t.Fatalf("parse the small source: %v", err)
			}
			var got []int
			for _, b := range testPolicySourceBreaks(fset, f) {
				got = append(got, b.rule)
			}
			slices.Sort(got)
			got = slices.Compact(got)
			if !slices.Equal(got, tc.want) {
				t.Errorf("breaks rules %v, want %v (ADR 0069 §21)", got, tc.want)
			}
		})
	}
}

// TestPolicySource runs the check over each source file of this package that
// is no test (ADR 0069 §21). No file and no line is excused.
func TestPolicySource(t *testing.T) {
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatalf("read the directory of the package: %v", err)
	}
	files := 0
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		files++
		fset := token.NewFileSet()
		f, err := parser.ParseFile(fset, name, nil, parser.SkipObjectResolution)
		if err != nil {
			t.Errorf("parse %s: %v", name, err)
			continue
		}
		for _, b := range testPolicySourceBreaks(fset, f) {
			t.Errorf("%s:%d: breaks rule %d of ADR 0069 §21: %s",
				name, b.pos.Line, b.rule, testPolicySourceText[b.rule])
		}
	}
	if files == 0 {
		t.Fatal("found no source file of the package to check")
	}
}
