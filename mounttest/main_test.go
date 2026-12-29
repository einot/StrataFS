// Package mounttest tests strata only through its mount point.
//
// Spec: ADR 0075 §1, §4 (the worker is the test binary itself, started again)
package mounttest

import (
	"os"
	"testing"

	"stratafs.test/mounttest/harness"
)

func TestMain(m *testing.M) {
	harness.WorkerMain()
	os.Exit(m.Run())
}
