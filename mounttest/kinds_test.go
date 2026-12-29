package mounttest

// The table of kinds: what the binary under test promises, and how its mount
// is made. No test asks the binary what it is.
//
// Spec: ADR 0075 §5

import (
	"fmt"
	"slices"
	"testing"

	"stratafs.test/mounttest/harness"
)

// kind is one row of the table of ADR 0075 §5.
type kind struct {
	name string
	// create holds the arguments of each command that makes the filesystem.
	// With none, the first mount makes it.
	create [][]string
	flags  []string
}

var kinds = []kind{
	{name: "blobfs", flags: []string{"--chunk-size", "4"}},
}

func kindOf(name string) (kind, error) {
	for _, k := range kinds {
		if k.name == name {
			return k, nil
		}
	}
	return kind{}, fmt.Errorf("%s: %q is not in the table of kinds", harness.EnvKind, name)
}

func (k kind) config(binary string) harness.Config {
	return harness.Config{Binary: binary, Create: k.create, Flags: k.flags}
}

func TestKinds(t *testing.T) {
	k, err := kindOf("blobfs")
	if err != nil {
		t.Fatal(err)
	}
	c := k.config("/bin/strata")
	if c.Binary != "/bin/strata" || len(c.Create) != 0 || !slices.Equal(c.Flags, []string{"--chunk-size", "4"}) {
		t.Errorf("the config of blobfs is %+v", c)
	}
	for _, name := range []string{"", "blob", "BLOBFS", "format3"} {
		if _, err := kindOf(name); err == nil {
			t.Errorf("the kind %q is not in the table, and gave no error", name)
		}
	}
}
