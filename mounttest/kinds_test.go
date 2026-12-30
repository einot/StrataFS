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
	// They run before the first mount, which needs a filesystem.
	create [][]string
	flags  []string
}

var kinds = []kind{
	{name: "format3", create: [][]string{{"admin", "create", "--bucket", "{bucket}", "--no-encryption", "--chunk-size", "4"}}},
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
	if len(kinds) != 1 {
		t.Errorf("the table has %d kinds, want only format3: %+v", len(kinds), kinds)
	}
	k, err := kindOf("format3")
	if err != nil {
		t.Fatal(err)
	}
	c := k.config("/bin/strata")
	create := [][]string{{"admin", "create", "--bucket", "{bucket}", "--no-encryption", "--chunk-size", "4"}}
	if c.Binary != "/bin/strata" || !slices.EqualFunc(c.Create, create, slices.Equal[[]string]) || len(c.Flags) != 0 {
		t.Errorf("the config of format3 is %+v, want the commands %q and no flags", c, create)
	}
	for _, name := range []string{"", "format", "FORMAT3", "blobfs"} {
		if _, err := kindOf(name); err == nil {
			t.Errorf("the kind %q is not in the table, and gave no error", name)
		}
	}
}
