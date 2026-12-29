package conformance

import (
	"slices"
	"testing"
)

// conformanceTest is one subtest of the suite. Its function makes its own
// filesystem, with newEnv or newBareEnv.
type conformanceTest struct {
	name string
	fn   func(t *testing.T, b backend)
}

// testGroup is the tests of one part of the contract.
type testGroup struct {
	name  string
	tests []conformanceTest
}

// testGroups returns every group of the suite.
func testGroups() []testGroup {
	return []testGroup{
		{"Names", nameTests},
		{"MaxFileSize", maxFileSizeTests},
		{"SetAttr", setAttrTests},
		{"ReadWrite", readWriteTests},
		{"Durability", durabilityTests},
		{"Creation", creationTests},
		{"CreateExclusive", createExclusiveTests},
		{"Removal", removalTests},
		{"ReadDir", readDirTests},
		{"Access", accessTests},
		{"Permission", permissionTests},
		{"Times", timesTests},
		{"ReadOnly", readOnlyTests},
	}
}

// runConformance runs every test of the suite against b.
func runConformance(t *testing.T, b backend) {
	for _, g := range testGroups() {
		runGroup(t, b, g)
	}
}

// runGroup runs one group against b. Its tests run at the same time, since each
// has a directory of its own, and a backend whose calls wait for the store spends
// most of a test waiting.
func runGroup(t *testing.T, b backend, g testGroup) {
	t.Run(g.name, func(t *testing.T) {
		for _, ct := range g.tests {
			t.Run(ct.name, func(t *testing.T) {
				t.Parallel()
				ct.fn(t, b)
			})
		}
	})
}

// runGroupNamed runs the group called name against b.
func runGroupNamed(t *testing.T, b backend, name string) {
	t.Helper()
	groups := testGroups()
	i := slices.IndexFunc(groups, func(g testGroup) bool { return g.name == name })
	if i < 0 {
		t.Fatalf("the suite has no group %q", name)
	}
	runGroup(t, b, groups[i])
}
