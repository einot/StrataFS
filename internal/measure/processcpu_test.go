//go:build unix

package measure_test

import (
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"strata/internal/measure"
)

// processTimes returns the user and the system CPU time of this process.
func processTimes(t *testing.T) (user, system time.Duration) {
	t.Helper()
	var ru syscall.Rusage
	if err := syscall.Getrusage(syscall.RUSAGE_SELF, &ru); err != nil {
		t.Fatalf("getrusage: %v", err)
	}
	return time.Duration(ru.Utime.Nano()), time.Duration(ru.Stime.Nano())
}

// docs/strata-measure.md §6: ProcessCPU is the user plus the system time of getrusage.
func TestProcessCPU(t *testing.T) {
	// Spend enough of both that neither one alone can pass for the sum.
	const enough = 20 * time.Millisecond
	dir := t.TempDir()
	data := make([]byte, 64<<10)
	for start := time.Now(); time.Since(start) < 2*time.Second; {
		if user, system := processTimes(t); user >= enough && system >= enough {
			break
		}
		sum := sha256.Sum256(data)
		copy(data, sum[:])
		for i := range 50 {
			name := filepath.Join(dir, fmt.Sprint(i))
			if err := os.WriteFile(name, sum[:], 0o600); err != nil {
				t.Fatal(err)
			}
			if _, err := os.ReadFile(name); err != nil {
				t.Fatal(err)
			}
		}
	}

	user, system := processTimes(t)
	got, ok := measure.ProcessCPU()
	userAfter, systemAfter := processTimes(t)
	if system <= 0 {
		t.Fatalf("the process has used %v of system time, so this test shows nothing", system)
	}
	if before, after := user+system, userAfter+systemAfter; !ok || got < before || got > after {
		t.Errorf("ProcessCPU = %v, %t; want from %v to %v, true", got, ok, before, after)
	}
}
