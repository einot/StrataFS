// Package harness_test tests the harness by its interface alone.
//
// Spec: ADR 0075 §1, §4 (the worker is the test binary itself, started again)
package harness_test

import (
	"os"
	"testing"

	"stratafs.test/mounttest/harness"
)

// asChild makes the run that TestCleanAfterKill kills, if this process was
// started for that. It is set only on Linux.
var asChild func()

func TestMain(m *testing.M) {
	harness.WorkerMain()
	if asChild != nil {
		asChild()
	}
	os.Exit(m.Run())
}
