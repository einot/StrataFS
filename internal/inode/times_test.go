package inode_test

// Test 10 of ADR 0065 §15: the times of a record, in nanoseconds since 1970 (§2).

import (
	"math"
	"math/rand/v2"
	"testing"
	"time"

	"strata/internal/inode"
)

// The first and the last time that a record can hold: 2^63 nanoseconds before
// 1970, and 2^63 - 1 after it.
var (
	firstTime = time.Date(1677, time.September, 21, 0, 12, 43, 145_224_192, time.UTC)
	lastTime  = time.Date(2262, time.April, 11, 23, 47, 16, 854_775_807, time.UTC)
)

// TestNanosOf covers the ends, and what is just inside and outside of them.
func TestNanosOf(t *testing.T) {
	year := func(y int) time.Time { return time.Date(y, time.June, 1, 0, 0, 0, 0, time.UTC) }
	for _, tc := range []struct {
		what string
		at   time.Time
		want int64
	}{
		{"the zero time.Time", time.Time{}, math.MinInt64},
		{"the year 1", year(1), math.MinInt64},
		{"the year 1000", year(1000), math.MinInt64},
		{"the year 1677", year(1677), math.MinInt64},
		{"the last nanosecond before the range", firstTime.Add(-1), math.MinInt64},
		{"the first nanosecond of the range", firstTime, math.MinInt64},
		{"the second nanosecond of the range", firstTime.Add(1), math.MinInt64 + 1},
		{"one nanosecond before 1970", time.Unix(0, -1), -1},
		{"1970", time.Unix(0, 0), 0},
		{"one second and 2 nanoseconds after 1970", time.Unix(1, 2), 1_000_000_002},
		{"the last second of 32 bits", time.Unix(math.MaxUint32, 999_999_999), 4_294_967_295_999_999_999},
		{"the last nanosecond but one of the range", lastTime.Add(-1), math.MaxInt64 - 1},
		{"the last nanosecond of the range", lastTime, math.MaxInt64},
		{"the first nanosecond after the range", lastTime.Add(1), math.MaxInt64},
		{"the year 2263", year(2263), math.MaxInt64},
		{"the year 2500", year(2500), math.MaxInt64},
		{"the year 2600", year(2600), math.MaxInt64},
		{"the year 3000", year(3000), math.MaxInt64},
		{"the year 9999", year(9999), math.MaxInt64},
		{"another time zone", time.Date(1970, time.January, 1, 1, 0, 0, 7, time.FixedZone("east", 3600)), 7},
	} {
		if got := inode.NanosOf(tc.at); got != tc.want {
			t.Errorf("%s: NanosOf(%v) = %d, want %d (ADR 0065 §2)", tc.what, tc.at, got, tc.want)
		}
	}
}

// TestTimeOf covers TimeOf, and the round trip through NanosOf.
func TestTimeOf(t *testing.T) {
	for _, tc := range []struct {
		ns   int64
		want time.Time
	}{
		{math.MinInt64, firstTime},
		{-1_000_000_001, time.Date(1969, time.December, 31, 23, 59, 58, 999_999_999, time.UTC)},
		{-1, time.Date(1969, time.December, 31, 23, 59, 59, 999_999_999, time.UTC)},
		{0, time.Date(1970, time.January, 1, 0, 0, 0, 0, time.UTC)},
		{1_000_000_002, time.Date(1970, time.January, 1, 0, 0, 1, 2, time.UTC)},
		{math.MaxInt64, lastTime},
	} {
		if got := inode.TimeOf(tc.ns); !got.Equal(tc.want) {
			t.Errorf("TimeOf(%d) = %v, want %v (ADR 0065 §2)", tc.ns, got.UTC(), tc.want)
		}
	}

	rng := rand.New(rand.NewPCG(65, 10))
	values := []int64{math.MinInt64, math.MinInt64 + 1, -1, 0, 1, math.MaxInt64 - 1, math.MaxInt64}
	for range 10_000 {
		values = append(values, int64(rng.Uint64()))
	}
	for _, ns := range values {
		if got := inode.NanosOf(inode.TimeOf(ns)); got != ns {
			t.Fatalf("NanosOf(TimeOf(%d)) = %d, want the same (ADR 0065 §2)", ns, got)
		}
	}
}
