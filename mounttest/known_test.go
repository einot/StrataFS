package mounttest

// Known differences: tests with fixed steps that fail because of an open issue.
//
// Spec: ADR 0075 §10

import (
	"fmt"
	"strings"
	"testing"

	"stratafs.test/mounttest/harness"
)

// knownDifference names a test with fixed steps, the kind of mount, and the
// open issue. A random history never has an entry.
type knownDifference struct {
	Test  string
	Kind  string
	Issue int
}

// knownDifferences is empty at first (ADR 0075 §10).
var knownDifferences []knownDifference

func findKnown(list []knownDifference, test, kind string) *knownDifference {
	for i := range list {
		if list[i].Test == test && list[i].Kind == kind {
			return &list[i]
		}
	}
	return nil
}

// ruling is what a test with fixed steps must do.
type ruling struct {
	Fails bool
	Note  string
}

// ruleKnown judges the end of a test. entry is nil if the test has none, and f
// is nil if the test succeeded. It has no side effects.
func ruleKnown(entry *knownDifference, f *harness.Failure) ruling {
	switch {
	case f == nil && entry == nil:
		return ruling{}
	case f == nil:
		return ruling{Fails: true, Note: fmt.Sprintf("%s passes with %s now: remove its entry for issue #%d", entry.Test, entry.Kind, entry.Issue)}
	case entry != nil && f.Class == harness.ClassWrong:
		return ruling{Note: fmt.Sprintf("known difference, issue #%d: %s", entry.Issue, f.Text)}
	}
	return ruling{Fails: true, Note: fmt.Sprintf("%s: %s", f.Class, f.Text)}
}

func TestKnownDifferences(t *testing.T) {
	entry := &knownDifference{Test: "TestSomething", Kind: "made-up", Issue: 4711}
	classes := []harness.Class{harness.ClassWrong, harness.ClassHang, harness.ClassEnded, harness.ClassHarness}

	if r := ruleKnown(nil, nil); r.Fails {
		t.Errorf("a success without an entry fails: %+v", r)
	}
	if r := ruleKnown(entry, nil); !r.Fails || !strings.Contains(r.Note, "4711") {
		t.Errorf("a success with an entry must fail and name the issue: %+v", r)
	}
	for _, class := range classes {
		f := &harness.Failure{Class: class, Step: 3, Text: "something"}
		if r := ruleKnown(nil, f); !r.Fails {
			t.Errorf("%s without an entry passes: %+v", class, r)
		}
		r := ruleKnown(entry, f)
		if class != harness.ClassWrong {
			if !r.Fails {
				t.Errorf("%s is never a known difference, and passes: %+v", class, r)
			}
			continue
		}
		if r.Fails || !strings.Contains(r.Note, "4711") {
			t.Errorf("a wrong result with an entry must pass and name the issue: %+v", r)
		}
	}
}

func TestKnownDifferencesAreFoundByTestAndKind(t *testing.T) {
	list := []knownDifference{{Test: "TestA", Kind: "made-up", Issue: 1}, {Test: "TestB", Kind: "made-up", Issue: 2}}
	if e := findKnown(list, "TestB", "made-up"); e == nil || e.Issue != 2 {
		t.Errorf("the entry of TestB is %+v", e)
	}
	if e := findKnown(list, "TestB", "format3"); e != nil {
		t.Errorf("an entry of another kind was found: %+v", e)
	}
	if e := findKnown(knownDifferences, "TestC", "made-up"); e != nil {
		t.Errorf("an entry of another test was found: %+v", e)
	}
}
