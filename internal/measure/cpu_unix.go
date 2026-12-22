//go:build unix

package measure

// The process's CPU time where getrusage exists.
//
// Spec: docs/strata-measure.md;
// docs/adr/0063-the-block-layer-checks-every-fetch-bounds-what-it-holds-and-decides-every-upload.md §13

import (
	"syscall"
	"time"
)

// ProcessCPU returns the process's user plus system CPU time, from getrusage(RUSAGE_SELF)
// in a file built for unix, and (0, false) in a file built for every other platform.
func ProcessCPU() (time.Duration, bool) {
	var ru syscall.Rusage
	if err := syscall.Getrusage(syscall.RUSAGE_SELF, &ru); err != nil {
		return 0, false
	}
	return time.Duration(ru.Utime.Nano() + ru.Stime.Nano()), true
}
