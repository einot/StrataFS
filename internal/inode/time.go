package inode

import (
	"math"
	"time"
)

// NanosOf returns t as a record holds it: nanoseconds since 1970. For a time
// outside the range, which is 1678 to 2262, it returns the nearest end. UnixNano
// is undefined there, so t is compared first (ADR 0065 §2).
func NanosOf(t time.Time) int64 {
	switch {
	case t.Before(TimeOf(math.MinInt64)):
		return math.MinInt64
	case t.After(TimeOf(math.MaxInt64)):
		return math.MaxInt64
	}
	return t.UnixNano()
}

// TimeOf returns the time that a record holds as ns.
func TimeOf(ns int64) time.Time {
	return time.Unix(0, ns)
}
