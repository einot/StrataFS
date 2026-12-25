//go:build !purego

// A test of ADR 0062 §10's step 4 and of property 24 of its §14, written without
// sight of the implementation. A purego build leaves it out, since Go stops such a
// program when it starts under GODEBUG=fips140=only.
package seal_test

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"strata/internal/seal"
)

const fipsChildVariable = "STRATA_SEAL_TEST_FIPS_CHILD"

const fipsChildDone = "every check of the FIPS 140-only child ran"

// The test runs itself again as a child, because Go reads the setting when a
// program starts.
func TestFIPS140OnlyRefusesEncryption(t *testing.T) {
	if os.Getenv(fipsChildVariable) != "" {
		fipsChild(t)
		return
	}
	executable, err := os.Executable()
	if err != nil {
		t.Fatalf("this test cannot find its own binary: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	child := exec.CommandContext(ctx, executable, "-test.run=^"+t.Name()+"$")
	child.Env = append(os.Environ(), "GODEBUG=fips140=only", fipsChildVariable+"=1")
	out, err := child.CombinedOutput()
	if err != nil {
		t.Errorf("the child under GODEBUG=fips140=only ended with %v, want status 0 (ADR 0062 §14, property 24):\n%s", err, out)
	}
	if !strings.Contains(string(out), fipsChildDone) {
		t.Errorf("the child did not print %q, want that line (ADR 0062 §14, property 24):\n%s", fipsChildDone, out)
	}
}

func fipsChild(t *testing.T) {
	block, err := aes.NewCipher(make([]byte, 32))
	if err != nil {
		t.Fatalf("aes.NewCipher under fips140=only: %v, want a cipher, or this test shows nothing", err)
	}
	if _, err := cipher.NewGCM(block); err == nil {
		t.Fatal("cipher.NewGCM works under fips140=only, so this test shows nothing (ADR 0062 §10)")
	}

	key := newKey(t, goldenKey())
	g2, g3 := unhex(t, g2Object), unhex(t, g3Object)
	checkNewKeyedConfigRefused(t, "fips140=only", 1048576, key, mNothing)
	checkUnlockKeyed(t, "fips140=only, G2.object with K", g2, key, mNothing)
	checkUnlockKeyed(t, "fips140=only, G2.object with a wrong key", g2, newKey(t, otherKey()), mKeyMismatch)
	checkUnlockKeyed(t, "fips140=only, G3.object", g3, key, mKeyNotUsed)
	checkUnlockKeyed(t, "fips140=only, a damaged object", g2[:len(g2)-1], key, mConfigDamaged)
	checkUnlockKeyedOtherFormat(t, "fips140=only, format 4", []byte(lineOne+"format 4\n"), key, 4)
	checkUnlockKeyed(t, "fips140=only, a nil key", g2, nil, mNoKey)
	checkNewKeyedConfigRefused(t, "fips140=only, a nil key", 1048576, nil, mNoKey)

	mustDestroy(t, key)
	checkUnlockKeyed(t, "fips140=only, a spent key", g2, key, mKeySpent)
	checkNewKeyedConfigRefused(t, "fips140=only, a spent key", 1048576, key, mKeySpent)

	object, err := seal.NewPlainConfig(1048576, seal.CompressionNone)
	if err != nil {
		t.Fatalf("NewPlainConfig under fips140=only: %v, want an object (ADR 0062 §14, property 24)", err)
	}
	mustUnlock(t, object)
	s := mustUnlock(t, g3)
	plaintext := []byte("strata")
	name, err := s.Name(seal.KindData, plaintext)
	if err != nil || name != unhexName(t, g6P1Name) {
		t.Errorf("a plain Name under fips140=only = %x, %v, want G6.P1.name (ADR 0062 §14, property 24)", name, err)
	}
	body := mustSeal(t, s, seal.KindData, plaintext)
	checkOpens(t, "fips140=only, a plain body", s, seal.KindData, name, body, plaintext)
	fsinfo := mustSealFsinfo(t, s, pat(300))
	if !bytes.Equal(fsinfo, unhex(t, g8Object)) {
		t.Error("a plain SealFsinfo under fips140=only gives another object, want G8.object (ADR 0062 §14, property 24)")
	}
	checkFsinfoOpens(t, "fips140=only, G8.object", s, fsinfo, pat(300))

	fmt.Println(fipsChildDone)
}
