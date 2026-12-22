//go:build !unix

package measure

import "time"

// ProcessCPU returns the process's user plus system CPU time, from getrusage(RUSAGE_SELF)
// in a file built for unix, and (0, false) in a file built for every other platform.
func ProcessCPU() (time.Duration, bool) {
	return 0, false
}
