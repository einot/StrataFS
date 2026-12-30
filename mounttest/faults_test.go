package mounttest

// The patches that make a strata with a fault fit, and what they make builds.
// This needs no mount. TestFaults in suite_test.go runs these builds.
//
// Spec: ADR 0075 §9

import (
	"os"
	"path/filepath"
	"testing"

	"stratafs.test/mounttest/harness"
)

const (
	// A cut is answered and not made.
	lostTruncate = "lost-truncate"
	// A change of the namespace is answered before it is stored.
	answerBeforeStored = "answer-before-stored"
)

// buildFault builds strata with a patch, in a new directory of the test. No run
// is made there, since Go removes it without a look at what is mounted.
func buildFault(t *testing.T, name string) string {
	t.Helper()
	source, err := filepath.Abs("..")
	if err != nil {
		t.Fatal(err)
	}
	patch, err := filepath.Abs(filepath.Join("faults", name+".patch"))
	if err != nil {
		t.Fatal(err)
	}
	binary, err := harness.BuildFault(source, patch, t.TempDir())
	if err != nil {
		t.Fatalf("%s: the patch does not fit any more, or its strata does not build: %v", name, err)
	}
	return binary
}

func TestTheFaultPatchesBuild(t *testing.T) {
	for _, name := range []string{lostTruncate, answerBeforeStored} {
		t.Run(name, func(t *testing.T) {
			info, err := os.Stat(buildFault(t, name))
			if err != nil {
				t.Fatal(err)
			}
			if !info.Mode().IsRegular() || info.Mode()&0o100 == 0 {
				t.Errorf("the build gave a file with the mode %s, want one that can be run", info.Mode())
			}
		})
	}
}
