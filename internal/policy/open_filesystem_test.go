// Clean-room tests of policy.OpenFilesystem, written from ADR 0062 §10 without
// sight of the implementation.
//
// They cover property 23 of ADR 0062 §14: the policy over every input.
package policy_test

import (
	"testing"

	"strata/internal/policy"
	"strata/internal/vfs"
)

// ofWant is the table of ADR 0062 §10.
func ofWant(p uint8, given, verified bool) error {
	switch {
	case p == 1 && !given:
		return nil
	case p == 1:
		return policy.ErrKeyNotUsed
	case p == 2 && !given:
		return policy.ErrKeyMissing
	case p == 2 && !verified:
		return policy.ErrKeyMismatch
	case p == 2:
		return nil
	}
	return vfs.ErrServerFault
}

// The table is spelled with 1 and 2, so the constants must have those values.
func TestOpenFilesystemProtectionValues(t *testing.T) {
	if policy.ProtectionNone != 1 {
		t.Errorf("ProtectionNone = %d, want 1 (ADR 0062 §10)", uint8(policy.ProtectionNone))
	}
	if policy.ProtectionKeyed != 2 {
		t.Errorf("ProtectionKeyed = %d, want 2 (ADR 0062 §10)", uint8(policy.ProtectionKeyed))
	}
}

func TestOpenFilesystemOverEveryInput(t *testing.T) {
	cases := 0
	for p := range 256 {
		for _, given := range []bool{false, true} {
			for _, verified := range []bool{false, true} {
				cases++
				got := policy.OpenFilesystem(policy.Protection(p), given, verified)
				want := ofWant(uint8(p), given, verified)
				if got != want {
					t.Errorf("OpenFilesystem(%d, given %t, verified %t) = %v, want exactly %v (ADR 0062 §10)",
						p, given, verified, got, want)
				}
			}
		}
	}
	if cases != 1024 {
		t.Errorf("checked %d inputs, want 1024, which is every input (ADR 0062 §14, property 23)", cases)
	}
}

func TestOpenFilesystemErrorTexts(t *testing.T) {
	for _, c := range []struct {
		name string
		err  error
		want string
	}{
		{"ErrKeyMissing", policy.ErrKeyMissing, "the filesystem is encrypted, and no key was given"},
		{"ErrKeyNotUsed", policy.ErrKeyNotUsed, "a key was given, and the filesystem is not encrypted; if it was created encrypted, its bucket was altered, so do not mount it without --key-file"},
		{"ErrKeyMismatch", policy.ErrKeyMismatch, "the key is not this filesystem's key, or its configuration object was altered"},
	} {
		if got := c.err.Error(); got != c.want {
			t.Errorf("%s says %q, want %q (ADR 0062 §10)", c.name, got, c.want)
		}
	}
}
