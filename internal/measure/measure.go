// Package measure runs the probes of strata-measure, latency and throughput, against
// an S3 bucket with strata's own client, and writes their tables.
//
// Spec: docs/strata-measure.md;
// docs/adr/0063-the-block-layer-checks-every-fetch-bounds-what-it-holds-and-decides-every-upload.md §13
package measure

import (
	"context"
	"errors"
	"io"
	"time"

	"strata/internal/store"
)

const RootPrefix = "strata-measure/"

// Store is all that the probes ask of a bucket. *store.S3 is one. It has no Delete.
type Store interface {
	Put(ctx context.Context, key string, data []byte) error
	Get(ctx context.Context, key string) ([]byte, error)
	Head(ctx context.Context, key string) (store.ObjectInfo, error)
	List(ctx context.Context, prefix, after string, max int) ([]store.ObjectInfo, error)
}

// Plan holds the sizes, counts and limits of the probes.
type Plan struct {
	LatencySizes    []int64       // bytes, in the order run
	Samples         int           // requests of each latency row
	ThroughputSizes []int64       // bytes, in the order run
	Parallel        []int         // requests at once, one step each, in the order run
	StepTime        time.Duration // a step starts no request after this
	StepBytes       int64         // a step starts no request that would pass this
}

// DefaultPlan returns ADR 0063 §13's plan: LatencySizes 4096, 65536, 1048576, 4194304;
// Samples 50; ThroughputSizes 65536, 1048576; Parallel 1, 2, 4, 8, 16, 32, 64, 128;
// StepTime 10s; StepBytes 536870912.
func DefaultPlan() Plan {
	return Plan{}
}

// Validate returns a non-nil error, naming the field, if: any size is below 1; Samples < 1;
// any Parallel < 1; StepTime <= 0; StepBytes is below the largest ThroughputSize; or a
// list that a selected probe needs is empty. (Run calls it with the probes selected.)
func (p Plan) Validate(probes Probes) error {
	return errors.New("not implemented")
}

type Probes uint8

const (
	ProbeLatency Probes = 1 << iota
	ProbeThroughput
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

// Row is one row of the latency probe.
type Row struct {
	Op       string // "put", "put-over", "head", "head-absent", "get"
	Size     int64
	OK       int
	Errors   int
	FirstErr string          // Error() of the first failure, "" if none
	Samples  []time.Duration // the successful requests' times, in the order made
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

// SmallOK && LargeOK
func (o O4) Judged() bool {
	return false
}

// Judged() && Large <= 2*Small
func (o O4) Holds() bool {
	return false
}

func JudgeO4(rows []Row) O4 {
	return O4{}
}

type Report struct {
	Latency    []Row
	O4         O4 // zero unless the latency probe ran
	Throughput []Step
}

// Run validates c, then runs the selected probes and writes their sections to c.Out as
// each row or step ends. It returns what it measured. If ctx ends, it starts no further
// request and returns the report so far with an error for which errors.Is(err, ctx.Err())
// holds. Before any request it refuses: a nil Store or Out; a Prefix that does not begin
// with RootPrefix, end with "/", and hold more than RootPrefix; an invalid Plan; Probes == 0.
// After those checks and before any request, it reads the 32-byte run key from Rand with
// io.ReadFull. If that read fails, it returns the error and makes no request.
func Run(ctx context.Context, c Config) (Report, error) {
	return Report{}, errors.New("not implemented")
}

// ForeignObjectError is CheckBucket's refusal.
type ForeignObjectError struct{ Key string }

// Error returns exactly:
//
//	"the bucket holds " + strconv.QuoteToASCII(Key) + ", which is not under strata-measure/; use a bucket made for strata-measure"
func (e *ForeignObjectError) Error() string {
	return ""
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
	return false, errors.New("not implemented")
}

// NewRunPrefix returns RootPrefix + now.UTC().Format("20060102T150405Z") + "-" + the lowercase
// hex of 4 bytes read from r + "/".
func NewRunPrefix(now time.Time, r io.Reader) (string, error) {
	return "", errors.New("not implemented")
}

// Percentile returns the nearest-rank p-th percentile of samples (which need not be sorted
// and are not changed): sort a copy ascending and take element ceil(p*n/100)-1. It returns
// false if samples is empty or p is outside 1..100.
func Percentile(samples []time.Duration, p int) (time.Duration, bool) {
	return 0, false
}

// SizeLabel: n > 0 and n % 1048576 == 0 -> "<n/1048576>MiB"; else n > 0 and n % 1024 == 0 ->
// "<n/1024>KiB"; else "<n>B".
func SizeLabel(n int64) string {
	return ""
}

// Escape returns s with each byte 0x20..0x7E kept and every other character written as its
// Go escape: for the rune (or invalid byte) at i, strconv.QuoteToASCII of it without the
// surrounding quotes.
func Escape(s string) string {
	return ""
}

// BodySeed returns the seed of the body with sequence number n: key with its bytes 24 to 31
// replaced by their XOR with n as a big-endian uint64.
func BodySeed(key [32]byte, n uint64) [32]byte {
	return [32]byte{}
}

// Body returns a newly allocated slice of size bytes, filled by
// rand.NewChaCha8(BodySeed(key, n)).Read, where rand is math/rand/v2.
func Body(key [32]byte, n uint64, size int64) []byte {
	return nil
}

// WriteLatencyHeader writes the latency section's heading and column titles.
func WriteLatencyHeader(w io.Writer, samples int) error {
	return errors.New("not implemented")
}

// WriteLatencyRow writes one latency row, and its error line if it has errors.
func WriteLatencyRow(w io.Writer, r Row) error {
	return errors.New("not implemented")
}

// WriteO4 writes the line that judges O4.
func WriteO4(w io.Writer, o O4) error {
	return errors.New("not implemented")
}

// WriteThroughputHeader writes the throughput section's heading and column titles.
func WriteThroughputHeader(w io.Writer, p Plan) error {
	return errors.New("not implemented")
}

// WriteStep writes one throughput step, and its error line if it has errors.
func WriteStep(w io.Writer, s Step) error {
	return errors.New("not implemented")
}
