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
	{name: "format3-async", create: [][]string{{"admin", "create", "--bucket", "{bucket}", "--no-encryption", "--chunk-size", "4"}},
		flags: []string{"--async-namespace"}},
}

// isAsync says that an answered change of the namespace is durable only after a
// later write that fsync or close confirmed (ADR 0075 §5).
func (k kind) isAsync() bool {
	return slices.Contains(k.flags, "--async-namespace")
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
	if len(kinds) != 2 {
		t.Errorf("the table has %d kinds, want only format3 and format3-async: %+v", len(kinds), kinds)
	}
	create := [][]string{{"admin", "create", "--bucket", "{bucket}", "--no-encryption", "--chunk-size", "4"}}
	for name, flags := range map[string][]string{"format3": nil, "format3-async": {"--async-namespace"}} {
		k, err := kindOf(name)
		if err != nil {
			t.Fatal(err)
		}
		c := k.config("/bin/strata")
		if c.Binary != "/bin/strata" || !slices.EqualFunc(c.Create, create, slices.Equal[[]string]) || !slices.Equal(c.Flags, flags) {
			t.Errorf("the config of %s is %+v, want the commands %q and the flags %q", name, c, create, flags)
		}
		if want := name == "format3-async"; k.isAsync() != want {
			t.Errorf("%s stores the namespace later: %v, want %v", name, k.isAsync(), want)
		}
	}
	for _, name := range []string{"", "format", "FORMAT3", "format2"} {
		if _, err := kindOf(name); err == nil {
			t.Errorf("the kind %q is not in the table, and gave no error", name)
		}
	}
}
