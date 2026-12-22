// Clean-room tests of seal.Kind, written from ADR 0062 §3 and §13 and ADR 0063 §3
// without sight of the implementation.
package seal_test

import (
	"fmt"
	"testing"

	"strata/internal/seal"
)

func TestKindValues(t *testing.T) {
	for i, k := range []seal.Kind{seal.KindData, seal.KindIndirect, seal.KindInodeFile, seal.KindDirent} {
		if int(k) != i+1 {
			t.Errorf("kind constant %d has the value %d, want %d (ADR 0062 §13)", i, uint8(k), i+1)
		}
	}
}

func TestKindOverEveryValue(t *testing.T) {
	valid := map[int][2]string{
		1: {"data", "b/"},
		2: {"indirect", "m/"},
		3: {"inode-file", "m/"},
		4: {"dirent", "m/"},
	}
	for i := range 256 {
		k := seal.Kind(i)
		want, ok := valid[i]
		if !ok {
			want = [2]string{fmt.Sprintf("kind(%d)", i), ""}
		}
		if got := k.Valid(); got != ok {
			t.Errorf("Kind(%d).Valid() = %t, want %t (ADR 0062 §13)", i, got, ok)
		}
		if got := k.String(); got != want[0] {
			t.Errorf("Kind(%d).String() = %q, want %q (ADR 0062 §13)", i, got, want[0])
		}
		if got := k.Prefix(); got != want[1] {
			t.Errorf("Kind(%d).Prefix() = %q, want %q (ADR 0062 §13, ADR 0063 §3)", i, got, want[1])
		}
	}
}
