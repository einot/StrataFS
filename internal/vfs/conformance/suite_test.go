package conformance

import "testing"

// conformanceTest is one subtest of the suite. Its function makes its own
// filesystem with newEnv.
type conformanceTest struct {
	name string
	fn   func(t *testing.T, b backend)
}

// runConformance runs every test of the suite against b.
func runConformance(t *testing.T, b backend) {
	groups := []struct {
		name  string
		tests []conformanceTest
	}{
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
		{"ReadOnly", readOnlyTests},
	}
	for _, g := range groups {
		t.Run(g.name, func(t *testing.T) {
			for _, ct := range g.tests {
				t.Run(ct.name, func(t *testing.T) { ct.fn(t, b) })
			}
		})
	}
}
