// Package measure runs the probes of strata-measure, latency, throughput and swap,
// against an S3 bucket with strata's own client, and writes their tables.
//
// Spec: docs/strata-measure.md;
// docs/adr/0063-the-block-layer-checks-every-fetch-bounds-what-it-holds-and-decides-every-upload.md §13
package measure

import (
	"context"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"strata/internal/store"
)

const RootPrefix = "strata-measure/"

// Store is all that the probes ask of a bucket. *store.S3 is one. It has no Delete.
type Store interface {
	Put(ctx context.Context, key string, data []byte) error
	Get(ctx context.Context, key string) ([]byte, error)
	Head(ctx context.Context, key string) (store.ObjectInfo, error)
	List(ctx context.Context, prefix, after string, max int) ([]store.ObjectInfo, error)
	// PutIfMatch writes only if the object's ETag is etag, or, for an empty etag, only if
	// there is no such object. It returns the new ETag.
	PutIfMatch(ctx context.Context, key string, data []byte, etag string) (string, error)
}

// Plan holds the sizes, counts and limits of the probes.
type Plan struct {
	LatencySizes    []int64       // bytes, in the order run
	Samples         int           // requests of each latency row
	ThroughputSizes []int64       // bytes, in the order run
	Parallel        []int         // requests at once, one step each, in the order run
	StepTime        time.Duration // a step starts no request after this
	StepBytes       int64         // a step starts no request that would pass this

	Swaps     int   // samples of each row of the swap probe
	SwapSize  int64 // bytes of the object that is swapped
	PointPuts []int // uploads at once before the swap, one row each, in the order run
	PointSize int64 // bytes of each of those uploads
}

// DefaultPlan returns ADR 0063 §13's plan: LatencySizes 4096, 65536, 1048576, 4194304;
// Samples 50; ThroughputSizes 65536, 1048576; Parallel 1, 2, 4, 8, 16, 32, 64, 128;
// StepTime 10s; StepBytes 536870912. For the swap probe, which §13 does not have, it gives
// Swaps 200; SwapSize 5100; PointPuts 1, 7; PointSize 65536.
func DefaultPlan() Plan {
	return Plan{
		LatencySizes:    []int64{4096, 65536, 1048576, 4194304},
		Samples:         50,
		ThroughputSizes: []int64{65536, 1048576},
		Parallel:        []int{1, 2, 4, 8, 16, 32, 64, 128},
		StepTime:        10 * time.Second,
		StepBytes:       536870912,

		Swaps:     200,
		SwapSize:  5100,
		PointPuts: []int{1, 7},
		PointSize: 65536,
	}
}

// Validate returns a non-nil error, naming the field, if: a value in LatencySizes or
// ThroughputSizes is below 1; Samples < 1; any Parallel < 1; StepTime <= 0; StepBytes is
// below the largest ThroughputSize; or a list that the latency or the throughput probe
// needs is empty, and that probe is selected. If ProbeSwap is selected, it does so also if
// Swaps, SwapSize, PointSize or any PointPuts is below 1. (Run calls it with the probes
// selected.)
func (p Plan) Validate(probes Probes) error {
	for _, n := range p.LatencySizes {
		if n < 1 {
			return fmt.Errorf("measure: LatencySizes holds %d, which is below 1", n)
		}
	}
	largest := int64(0)
	for _, n := range p.ThroughputSizes {
		if n < 1 {
			return fmt.Errorf("measure: ThroughputSizes holds %d, which is below 1", n)
		}
		largest = max(largest, n)
	}
	if p.Samples < 1 {
		return fmt.Errorf("measure: Samples is %d, which is below 1", p.Samples)
	}
	for _, n := range p.Parallel {
		if n < 1 {
			return fmt.Errorf("measure: Parallel holds %d, which is below 1", n)
		}
	}
	if p.StepTime <= 0 {
		return fmt.Errorf("measure: StepTime is %v, which is not above 0", p.StepTime)
	}
	if p.StepBytes < largest {
		return fmt.Errorf("measure: StepBytes is %d, which is below %d", p.StepBytes, largest)
	}
	if probes&ProbeLatency != 0 && len(p.LatencySizes) == 0 {
		return errors.New("measure: LatencySizes is empty")
	}
	if probes&ProbeThroughput != 0 {
		if len(p.ThroughputSizes) == 0 {
			return errors.New("measure: ThroughputSizes is empty")
		}
		if len(p.Parallel) == 0 {
			return errors.New("measure: Parallel is empty")
		}
	}
	if probes&ProbeSwap != 0 {
		if p.Swaps < 1 {
			return fmt.Errorf("measure: Swaps is %d, which is below 1", p.Swaps)
		}
		if p.SwapSize < 1 {
			return fmt.Errorf("measure: SwapSize is %d, which is below 1", p.SwapSize)
		}
		for _, n := range p.PointPuts {
			if n < 1 {
				return fmt.Errorf("measure: PointPuts holds %d, which is below 1", n)
			}
		}
		if p.PointSize < 1 {
			return fmt.Errorf("measure: PointSize is %d, which is below 1", p.PointSize)
		}
	}
	return nil
}

type Probes uint8

const (
	ProbeLatency Probes = 1 << iota
	ProbeThroughput
	ProbeSwap
	ProbeAll = ProbeLatency | ProbeThroughput
)

type Config struct {
	Store  Store
	Out    io.Writer
	Prefix string // the run's prefix from NewRunPrefix
	Plan   Plan
	Probes Probes
	Clock  func() time.Time             // nil: time.Now. May be called from many goroutines at once.
	Rand   io.Reader                    // nil: crypto/rand.Reader. Run reads the run key from it once.
	CPU    func() (time.Duration, bool) // nil: ProcessCPU. May be called from any goroutine.
}

// Row is one row of the latency probe or of the swap probe.
type Row struct {
	// Op is "put", "put-over", "head", "head-absent" or "get" in the latency probe, and
	// "swap" or "point-N" in the swap probe, with N in decimal.
	Op       string
	Size     int64
	OK       int
	Errors   int
	FirstErr string          // text of the first failure (§7.5), "" if none
	Samples  []time.Duration // the successful requests' or samples' times, in the order made
}

// Step is one step of the throughput probe.
type Step struct {
	Op       string // "put" or "get"
	Size     int64
	Parallel int
	OK       int
	Errors   int
	FirstErr string
	Elapsed  time.Duration // Clock at the step's end minus Clock at its start
	CPU      time.Duration // CPU() at the end minus at the start
	CPUKnown bool          // both CPU() calls returned true
	Procs    int           // runtime.GOMAXPROCS(0) at the step's start
}

const (
	O4SmallSize = 4096
	O4LargeSize = 65536
)

// O4 is the owner's rule O4 for one store.
type O4 struct {
	Small, Large     time.Duration // medians (Percentile 50) of the get rows at O4SmallSize and O4LargeSize
	SmallOK, LargeOK bool          // that row exists and has OK > 0
}

// Judged reports whether the rule can be judged: SmallOK && LargeOK.
func (o O4) Judged() bool {
	return o.SmallOK && o.LargeOK
}

// Holds reports whether the store meets the rule: Judged() && Large <= 2*Small.
func (o O4) Holds() bool {
	return o.Judged() && o.Large <= 2*o.Small
}

// JudgeO4 takes the medians of the rule O4 from the get rows of rows.
func JudgeO4(rows []Row) O4 {
	var o O4
	for _, r := range rows {
		if r.Op != "get" {
			continue
		}
		median, _ := Percentile(r.Samples, 50)
		switch r.Size {
		case O4SmallSize:
			o.Small, o.SmallOK = median, r.OK > 0
		case O4LargeSize:
			o.Large, o.LargeOK = median, r.OK > 0
		}
	}
	return o
}

type Report struct {
	Latency    []Row
	O4         O4 // zero unless the latency probe ran
	Throughput []Step
	Swap       []Row
}

// ForeignObjectError is CheckBucket's refusal.
type ForeignObjectError struct{ Key string }

// Error returns exactly:
//
//	"the bucket holds " + strconv.QuoteToASCII(Key) + ", which is not under strata-measure/; use a bucket made for strata-measure"
func (e *ForeignObjectError) Error() string {
	return "the bucket holds " + strconv.QuoteToASCII(e.Key) + ", which is not under strata-measure/; use a bucket made for strata-measure"
}

// CheckBucket makes at most two calls, both List with max 1:
//  1. List(ctx, "", "", 1). No key: return false, nil. A key not beginning with RootPrefix:
//     return false, &ForeignObjectError{Key}.
//  2. List(ctx, "", RootPrefix+"\U0010FFFF", 1). Any key: return false, &ForeignObjectError{Key}.
//     No key: return true, nil (earlier runs' objects are there).
//
// A List error is returned wrapped, with the text "listing the bucket: " before it. It calls
// nothing but List.
func CheckBucket(ctx context.Context, s Store) (earlier bool, err error) {
	first, err := s.List(ctx, "", "", 1)
	if err != nil {
		return false, fmt.Errorf("listing the bucket: %w", err)
	}
	if len(first) == 0 {
		return false, nil
	}
	if !strings.HasPrefix(first[0].Key, RootPrefix) {
		return false, &ForeignObjectError{Key: first[0].Key}
	}

	// The first key is under RootPrefix, so a foreign key can only sort after
	// all of RootPrefix's. U+10FFFF is the largest code point, and its UTF-8
	// form, F4 8F BF BF, sorts after that of every other valid character. So
	// in byte order this bound sorts after every key under RootPrefix, except
	// a longer one whose next character is U+10FFFF, and before every foreign
	// key that sorts after RootPrefix's. strata-measure writes no key of the
	// excepted kind. One that is there is refused as foreign, so the error can
	// only refuse a bucket, never accept one.
	last, err := s.List(ctx, "", RootPrefix+"\U0010FFFF", 1)
	if err != nil {
		return false, fmt.Errorf("listing the bucket: %w", err)
	}
	if len(last) > 0 {
		return false, &ForeignObjectError{Key: last[0].Key}
	}
	return true, nil
}

// NewRunPrefix returns RootPrefix + now.UTC().Format("20060102T150405Z") + "-" + the lowercase
// hex of 4 bytes read from r + "/".
func NewRunPrefix(now time.Time, r io.Reader) (string, error) {
	var id [4]byte
	if _, err := io.ReadFull(r, id[:]); err != nil {
		return "", fmt.Errorf("making the run's prefix: %w", err)
	}
	return RootPrefix + now.UTC().Format("20060102T150405Z") + "-" + hex.EncodeToString(id[:]) + "/", nil
}

// Percentile returns the nearest-rank p-th percentile of samples (which need not be sorted
// and are not changed): sort a copy ascending and take element ceil(p*n/100)-1. It returns
// false if samples is empty or p is outside 1..100.
func Percentile(samples []time.Duration, p int) (time.Duration, bool) {
	if len(samples) == 0 || p < 1 || p > 100 {
		return 0, false
	}
	sorted := slices.Clone(samples)
	slices.Sort(sorted)
	return sorted[(p*len(sorted)+99)/100-1], true
}

// SizeLabel: n > 0 and n % 1048576 == 0 -> "<n/1048576>MiB"; else n > 0 and n % 1024 == 0 ->
// "<n/1024>KiB"; else "<n>B".
func SizeLabel(n int64) string {
	switch {
	case n > 0 && n%1048576 == 0:
		return strconv.FormatInt(n/1048576, 10) + "MiB"
	case n > 0 && n%1024 == 0:
		return strconv.FormatInt(n/1024, 10) + "KiB"
	}
	return strconv.FormatInt(n, 10) + "B"
}

// Escape returns s with each byte 0x20..0x7E kept and every other character written as its
// Go escape: for the rune (or invalid byte) at i, strconv.QuoteToASCII of it without the
// surrounding quotes.
func Escape(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); {
		if c := s[i]; c >= 0x20 && c < 0x7F {
			b.WriteByte(c)
			i++
			continue
		}
		// One byte long for a byte that is not UTF-8, which is then escaped as
		// that byte.
		_, size := utf8.DecodeRuneInString(s[i:])
		q := strconv.QuoteToASCII(s[i : i+size])
		b.WriteString(q[1 : len(q)-1])
		i += size
	}
	return b.String()
}

// BodySeed returns the seed of the body with sequence number n: key with its bytes 24 to 31
// replaced by their XOR with n as a big-endian uint64.
func BodySeed(key [32]byte, n uint64) [32]byte {
	binary.BigEndian.PutUint64(key[24:], binary.BigEndian.Uint64(key[24:])^n)
	return key
}

// Body returns a newly allocated slice of size bytes, filled by
// rand.NewChaCha8(BodySeed(key, n)).Read, where rand is math/rand/v2.
func Body(key [32]byte, n uint64, size int64) []byte {
	b := make([]byte, size)
	// Read always fills b and returns a nil error.
	_, _ = rand.NewChaCha8(BodySeed(key, n)).Read(b)
	return b
}

// cut returns the first 200 bytes of s, or s if it is shorter.
func cut(s string) string {
	if len(s) > 200 {
		return s[:200]
	}
	return s
}

// ms returns the p-th percentile of r's samples in milliseconds, or "-".
func ms(r Row, p int) string {
	d, ok := Percentile(r.Samples, p)
	if r.OK == 0 || !ok {
		return "-"
	}
	return fmt.Sprintf("%.3f", float64(d)/1e6)
}

// WriteLatencyHeader writes the latency section's heading and column titles.
func WriteLatencyHeader(w io.Writer, samples int) error {
	if _, err := fmt.Fprintf(w, "\nlatency: %d requests each, one at a time, in milliseconds\n", samples); err != nil {
		return err
	}
	return writeRowTitles(w)
}

// WriteSwapHeader writes the swap section's heading and column titles.
func WriteSwapHeader(w io.Writer, samples int) error {
	if _, err := fmt.Fprintf(w, "\nswap: %d samples each, one at a time, in milliseconds\n", samples); err != nil {
		return err
	}
	return writeRowTitles(w)
}

// writeRowTitles writes the column titles of the rows that WriteLatencyRow writes.
func writeRowTitles(w io.Writer) error {
	_, err := fmt.Fprintf(w, "%-12s %6s %4s %6s %9s %9s %9s\n", "op", "size", "ok", "errors", "p50", "p90", "p99")
	return err
}

// WriteLatencyRow writes one row of the latency or the swap probe, and its error line if
// it has errors.
func WriteLatencyRow(w io.Writer, r Row) error {
	_, err := fmt.Fprintf(w, "%-12s %6s %4d %6d %9s %9s %9s\n", r.Op, SizeLabel(r.Size), r.OK, r.Errors, ms(r, 50), ms(r, 90), ms(r, 99))
	if err != nil || r.Errors <= 0 {
		return err
	}
	_, err = fmt.Fprintf(w, "  error op=%s size=%s count=%d first=%s\n", r.Op, SizeLabel(r.Size), r.Errors, strconv.QuoteToASCII(cut(r.FirstErr)))
	return err
}

// WriteO4 writes the line that judges O4.
func WriteO4(w io.Writer, o O4) error {
	if !o.Judged() {
		missing := "4KiB and 64KiB"
		if o.SmallOK {
			missing = "64KiB"
		} else if o.LargeOK {
			missing = "4KiB"
		}
		_, err := fmt.Fprintf(w, "o4: cannot judge: no successful get at %s\n", missing)
		return err
	}
	ratio := "-"
	if o.Small != 0 {
		ratio = fmt.Sprintf("%.2f", float64(o.Large)/float64(o.Small))
	}
	rule := "fails"
	if o.Holds() {
		rule = "holds"
	}
	_, err := fmt.Fprintf(w, "o4: median get 4KiB=%.3fms 64KiB=%.3fms ratio=%s rule=%s\n", float64(o.Small)/1e6, float64(o.Large)/1e6, ratio, rule)
	return err
}

// WriteThroughputHeader writes the throughput section's heading and column titles.
func WriteThroughputHeader(w io.Writer, p Plan) error {
	if _, err := fmt.Fprintf(w, "\nthroughput: each step stops after %s or %s, per second\n", p.StepTime.String(), SizeLabel(p.StepBytes)); err != nil {
		return err
	}
	_, err := fmt.Fprintf(w, "%-4s %6s %8s %8s %6s %8s %9s %9s %5s\n", "op", "size", "parallel", "requests", "errors", "seconds", "MiB/s", "req/s", "cpu%")
	return err
}

// WriteStep writes one throughput step, and its error line if it has errors.
func WriteStep(w io.Writer, s Step) error {
	sec := s.Elapsed.Seconds()
	mibs, reqs := "-", "-"
	if s.Elapsed != 0 {
		mibs = fmt.Sprintf("%.1f", float64(s.OK)*float64(s.Size)/1048576/sec)
		reqs = fmt.Sprintf("%.1f", float64(s.OK)/sec)
	}
	cpu := "-"
	if s.CPUKnown && s.Elapsed != 0 && s.Procs >= 1 {
		cpu = fmt.Sprintf("%.0f", 100*float64(s.CPU)/(float64(s.Elapsed)*float64(s.Procs)))
	}
	_, err := fmt.Fprintf(w, "%-4s %6s %8d %8d %6d %8.2f %9s %9s %5s\n", s.Op, SizeLabel(s.Size), s.Parallel, s.OK, s.Errors, sec, mibs, reqs, cpu)
	if err != nil || s.Errors <= 0 {
		return err
	}
	_, err = fmt.Fprintf(w, "  error op=%s size=%s parallel=%d count=%d first=%s\n", s.Op, SizeLabel(s.Size), s.Parallel, s.Errors, strconv.QuoteToASCII(cut(s.FirstErr)))
	return err
}
