package fsinfo_test

// Test 13 of ADR 0067 §13: the texts of §1. Also KnownLevel and NewID (§12).

import (
	"math"
	"testing"

	"strata/internal/fsinfo"
)

func TestKnownLevel(t *testing.T) {
	if fsinfo.KnownLevel != 1 {
		t.Errorf("KnownLevel = %d, want 1 (ADR 0067 §1)", fsinfo.KnownLevel)
	}
}

// TestLevelTexts has the texts without the name of the store, which the caller puts
// before them (ADR 0067 §7).
func TestLevelTexts(t *testing.T) {
	for _, tc := range []struct {
		level            uint32
		refusal, warning string
	}{
		{
			2,
			"the filesystem has level 2, and this release of strata knows levels up to 1; use a release that knows level 2, or mount with --read-only",
			"the filesystem has level 2, and this release of strata knows levels up to 1; some data may be unreadable with this release, and gives an I/O error; a release that knows level 2 can read all of it",
		},
		{
			math.MaxUint32,
			"the filesystem has level 4294967295, and this release of strata knows levels up to 1; use a release that knows level 4294967295, or mount with --read-only",
			"the filesystem has level 4294967295, and this release of strata knows levels up to 1; some data may be unreadable with this release, and gives an I/O error; a release that knows level 4294967295 can read all of it",
		},
	} {
		var err error = &fsinfo.LevelError{Level: tc.level}
		if got := err.Error(); got != tc.refusal {
			t.Errorf("the text of LevelError for level %d is\n%q, want\n%q (ADR 0067 §1)", tc.level, got, tc.refusal)
		}
		if got := fsinfo.LevelWarning(tc.level); got != tc.warning {
			t.Errorf("LevelWarning(%d) is\n%q, want\n%q (ADR 0067 §1)", tc.level, got, tc.warning)
		}
	}
}

// TestNewID covers ADR 0067 §4 and §12: 16 random bytes, not all zero. A byte that is
// the same in every ID would not be random.
func TestNewID(t *testing.T) {
	const draws = 1000
	seen := make(map[fsinfo.ID]bool)
	first := fsinfo.NewID()
	var varies [16]bool
	for range draws {
		x := fsinfo.NewID()
		if x == (fsinfo.ID{}) {
			t.Fatal("NewID gives the zero ID, which is neither a writer nor an attempt (ADR 0067 §12)")
		}
		if seen[x] || x == first {
			t.Fatalf("NewID gives %x twice (ADR 0067 §4)", x)
		}
		seen[x] = true
		for i := range x {
			varies[i] = varies[i] || x[i] != first[i]
		}
	}
	for i, v := range varies {
		if !v {
			t.Errorf("byte %d is %#02x in %d IDs, want 16 random bytes (ADR 0067 §4)", i, first[i], draws+1)
		}
	}
}
