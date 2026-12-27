package measure_test

// Tests of the parts of internal/measure that Run is built from: docs/strata-measure.md
// §6, §7.3, §8.2, §8.3 and §8.4.

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"math/rand/v2"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"strata/internal/measure"
)

// §6 and §8.4: the nearest rank, on a copy.
func TestPercentile(t *testing.T) {
	var samples []time.Duration
	for i := 1; i <= 50; i++ {
		samples = append(samples, time.Duration(i)*time.Millisecond)
	}
	rand.New(rand.NewPCG(1, 2)).Shuffle(len(samples), func(i, j int) {
		samples[i], samples[j] = samples[j], samples[i]
	})
	before := slices.Clone(samples)
	for p, want := range map[int]time.Duration{50: 25, 90: 45, 99: 50} {
		got, ok := measure.Percentile(samples, p)
		if !ok || got != want*time.Millisecond {
			t.Errorf("Percentile(1..50 ms, %d) = %v, %t; want %dms, true", p, got, ok, want)
		}
	}
	if !slices.Equal(samples, before) {
		t.Error("Percentile reordered its input")
	}
	// 200 samples, as a row of the swap probe has them.
	var swaps []time.Duration
	for i := 200; i >= 1; i-- {
		swaps = append(swaps, time.Duration(i)*time.Millisecond)
	}
	for p, want := range map[int]time.Duration{50: 100, 90: 180, 99: 198} {
		got, ok := measure.Percentile(swaps, p)
		if !ok || got != want*time.Millisecond {
			t.Errorf("Percentile(1..200 ms, %d) = %v, %t; want %dms, true", p, got, ok, want)
		}
	}
	one := []time.Duration{7 * time.Millisecond}
	for p := 1; p <= 100; p++ {
		if got, ok := measure.Percentile(one, p); !ok || got != one[0] {
			t.Errorf("Percentile(one sample, %d) = %v, %t; want 7ms, true", p, got, ok)
		}
	}
	for _, p := range []int{0, 101} {
		if got, ok := measure.Percentile(samples, p); ok {
			t.Errorf("Percentile(50 samples, %d) = %v, true; want false", p, got)
		}
	}
	if got, ok := measure.Percentile(nil, 50); ok {
		t.Errorf("Percentile(nil, 50) = %v, true; want false", got)
	}
}

// §6 and §8.4: O4 compares the medians of the get rows of 4 KiB and 64 KiB.
func TestJudgeO4(t *testing.T) {
	// row returns a row of three samples whose median is the given one.
	row := func(op string, size int64, median time.Duration) measure.Row {
		return measure.Row{Op: op, Size: size, OK: 3, Samples: []time.Duration{time.Hour, median, 1}}
	}
	const ms = time.Millisecond
	small := row("get", 4096, 10*ms)
	failed := func(size int64) measure.Row {
		return measure.Row{Op: "get", Size: size, Errors: 3, FirstErr: "x"}
	}
	for _, tc := range []struct {
		name          string
		rows          []measure.Row
		judged, holds bool
	}{
		{"exactly twice", []measure.Row{small, row("get", 65536, 20*ms)}, true, true},
		{"a nanosecond above twice", []measure.Row{small, row("get", 65536, 20*ms+1)}, true, false},
		{"no large row", []measure.Row{small}, false, false},
		{"no small row", []measure.Row{row("get", 65536, 20*ms)}, false, false},
		{"no rows", nil, false, false},
		{"large with no success", []measure.Row{small, failed(65536)}, false, false},
		{"small with no success", []measure.Row{failed(4096), row("get", 65536, 20*ms)}, false, false},
		{"other ops of the two sizes", []measure.Row{row("put", 4096, ms), row("head", 65536, ms)}, false, false},
		{"other sizes of get", []measure.Row{row("get", 1048576, ms), row("get", 4194304, ms)}, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			o := measure.JudgeO4(tc.rows)
			if o.Judged() != tc.judged || o.Holds() != tc.holds {
				t.Errorf("Judged, Holds = %t, %t; want %t, %t (%+v)", o.Judged(), o.Holds(), tc.judged, tc.holds, o)
			}
		})
	}

	// The other rows of a run do not change the medians.
	got := measure.JudgeO4([]measure.Row{
		row("put", 4096, ms), row("put-over", 4096, ms), row("head", 4096, ms), row("head-absent", 4096, ms),
		small,
		row("put", 65536, ms), row("put-over", 65536, ms), row("head", 65536, ms), row("head-absent", 65536, ms),
		row("get", 65536, 15*ms),
		row("get", 1048576, 500*ms),
	})
	want := measure.O4{Small: 10 * ms, Large: 15 * ms, SmallOK: true, LargeOK: true}
	if got != want {
		t.Errorf("JudgeO4 = %+v, want %+v", got, want)
	}
}

// §6: DefaultPlan's doc comment.
func TestDefaultPlan(t *testing.T) {
	want := measure.Plan{
		LatencySizes:    []int64{4096, 65536, 1048576, 4194304},
		Samples:         50,
		ThroughputSizes: []int64{65536, 1048576},
		Parallel:        []int{1, 2, 4, 8, 16, 32, 64, 128},
		StepTime:        10 * time.Second,
		StepBytes:       536870912,
		Swaps:           200,
		SwapSize:        5100,
		PointPuts:       []int{1, 7},
		PointSize:       65536,
	}
	got := measure.DefaultPlan()
	if !reflect.DeepEqual(got, want) {
		t.Errorf("DefaultPlan() = %+v, want %+v", got, want)
	}
	if err := got.Validate(measure.ProbeAll | measure.ProbeSwap); err != nil {
		t.Errorf("DefaultPlan().Validate(ProbeAll|ProbeSwap) = %v, want nil", err)
	}
}

// §8.2: every literal example, byte for byte.
func TestWriterExamples(t *testing.T) {
	var samples []time.Duration
	for i := range 48 {
		samples = append(samples, time.Duration((i+1)*1234567))
	}
	latencyRow1 := measure.Row{Op: "get", Size: 65536, OK: 48, Errors: 2,
		FirstErr: "store: GET /b/k: HTTP 503", Samples: samples}
	latencyRow2 := measure.Row{Op: "head-absent", Size: 4096, OK: 0, Errors: 50, FirstErr: "denied\x1b[31m"}
	latencyRow3 := measure.Row{Op: "swap", Size: 5100, OK: 0, Errors: 200,
		FirstErr: "store: operation not supported by backend"}
	step1 := measure.Step{Op: "put", Size: 65536, Parallel: 16, OK: 1000, Errors: 3,
		FirstErr: "store: PUT /b/k: HTTP 503", Elapsed: 4 * time.Second, CPU: 3 * time.Second,
		CPUKnown: true, Procs: 8}
	step2 := measure.Step{Op: "get", Size: 1048576, Parallel: 128, OK: 0, Errors: 0, Elapsed: 0,
		CPUKnown: false, Procs: 8}
	o4 := func(o measure.O4) func(io.Writer) error {
		return func(w io.Writer) error { return measure.WriteO4(w, o) }
	}

	for _, tc := range []struct {
		name  string
		write func(io.Writer) error
		want  string
	}{
		{"latency header", func(w io.Writer) error { return measure.WriteLatencyHeader(w, 50) }, `
latency: 50 requests each, one at a time, in milliseconds
op             size   ok errors       p50       p90       p99
`},
		{"latency row 1", func(w io.Writer) error { return measure.WriteLatencyRow(w, latencyRow1) },
			`get           64KiB   48      2    29.630    54.321    59.259
  error op=get size=64KiB count=2 first="store: GET /b/k: HTTP 503"
`},
		{"latency row 2", func(w io.Writer) error { return measure.WriteLatencyRow(w, latencyRow2) },
			`head-absent    4KiB    0     50         -         -         -
  error op=head-absent size=4KiB count=50 first="denied\x1b[31m"
`},
		{"latency row 3", func(w io.Writer) error { return measure.WriteLatencyRow(w, latencyRow3) },
			`swap          5100B    0    200         -         -         -
  error op=swap size=5100B count=200 first="store: operation not supported by backend"
`},
		{"swap header", func(w io.Writer) error { return measure.WriteSwapHeader(w, 200) }, `
swap: 200 samples each, one at a time, in milliseconds
op             size   ok errors       p50       p90       p99
`},
		{"o4 holds", o4(measure.O4{Small: 12345678, Large: 23456789, SmallOK: true, LargeOK: true}),
			"o4: median get 4KiB=12.346ms 64KiB=23.457ms ratio=1.90 rule=holds\n"},
		{"o4 fails", o4(measure.O4{Small: 10000000, Large: 25000000, SmallOK: true, LargeOK: true}),
			"o4: median get 4KiB=10.000ms 64KiB=25.000ms ratio=2.50 rule=fails\n"},
		{"o4 zero medians", o4(measure.O4{Small: 0, Large: 0, SmallOK: true, LargeOK: true}),
			"o4: median get 4KiB=0.000ms 64KiB=0.000ms ratio=- rule=holds\n"},
		{"o4 no large", o4(measure.O4{SmallOK: true}), "o4: cannot judge: no successful get at 64KiB\n"},
		{"o4 no small", o4(measure.O4{LargeOK: true}), "o4: cannot judge: no successful get at 4KiB\n"},
		{"o4 neither", o4(measure.O4{}), "o4: cannot judge: no successful get at 4KiB and 64KiB\n"},
		{"throughput header",
			func(w io.Writer) error { return measure.WriteThroughputHeader(w, measure.DefaultPlan()) }, `
throughput: each step stops after 10s or 512MiB, per second
op     size parallel requests errors  seconds     MiB/s     req/s  cpu%
`},
		{"step 1", func(w io.Writer) error { return measure.WriteStep(w, step1) },
			`put   64KiB       16     1000      3     4.00      15.6     250.0     9
  error op=put size=64KiB parallel=16 count=3 first="store: PUT /b/k: HTTP 503"
`},
		{"step 2", func(w io.Writer) error { return measure.WriteStep(w, step2) },
			"get    1MiB      128        0      0     0.00         -         -     -\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := render(t, tc.write); got != tc.want {
				t.Errorf("wrote\n%q\nwant\n%q", got, tc.want)
			}
		})
	}
}

// §8.2 and §8.3: a first error is cut to 200 bytes and then quoted.
func TestWritersCutAndQuoteTheFirstError(t *testing.T) {
	// The first 8 bytes are an escape sequence, a C1 control and an invalid byte. The
	// 200th byte is the first of the two bytes of U+0162, so the cut splits it.
	text := "\x1b[31m\u009b\xff" + strings.Repeat("a", 191) + "\u0162" + strings.Repeat("b", 99)
	if len(text) != 300 {
		t.Fatalf("the test's text has %d bytes, want 300", len(text))
	}
	want := ` first="\x1b[31m\u009b\xff` + strings.Repeat("a", 191) + `\xc5"` + "\n"
	row := render(t, func(w io.Writer) error {
		return measure.WriteLatencyRow(w, measure.Row{Op: "put", Size: 4096, Errors: 1, FirstErr: text})
	})
	if !strings.HasSuffix(row, want) {
		t.Errorf("WriteLatencyRow wrote %q, which does not end with %q", row, want)
	}
	step := render(t, func(w io.Writer) error {
		return measure.WriteStep(w, measure.Step{Op: "put", Size: 4096, Parallel: 1, Errors: 1, FirstErr: text})
	})
	if !strings.HasSuffix(step, want) {
		t.Errorf("WriteStep wrote %q, which does not end with %q", step, want)
	}
}

// §6: SizeLabel.
func TestSizeLabel(t *testing.T) {
	for n, want := range map[int64]string{
		4096: "4KiB", 65536: "64KiB", 1048576: "1MiB", 4194304: "4MiB", 1000: "1000B", 536870912: "512MiB", 0: "0B",
	} {
		if got := measure.SizeLabel(n); got != want {
			t.Errorf("SizeLabel(%d) = %q, want %q", n, got, want)
		}
	}
}

// §8.2, WriteStep: the last column.
func TestWriteStepCPU(t *testing.T) {
	const s = time.Second
	for _, tc := range []struct {
		name string
		step measure.Step
		want string
	}{
		{"known", measure.Step{Elapsed: 4 * s, CPU: 2 * s, CPUKnown: true, Procs: 2}, "25"},
		{"unknown", measure.Step{Elapsed: 4 * s, CPU: 2 * s, CPUKnown: false, Procs: 2}, "-"},
		{"no time", measure.Step{Elapsed: 0, CPU: 2 * s, CPUKnown: true, Procs: 2}, "-"},
		{"no processors", measure.Step{Elapsed: 4 * s, CPU: 2 * s, CPUKnown: true, Procs: 0}, "-"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tc.step.Op, tc.step.Size, tc.step.Parallel, tc.step.OK = "put", 4096, 1, 1
			line := render(t, func(w io.Writer) error { return measure.WriteStep(w, tc.step) })
			fields := strings.Fields(line)
			if len(fields) != 9 || fields[8] != tc.want {
				t.Errorf("wrote %q; want nine fields, the last %q", line, tc.want)
			}
		})
	}
}

// §8.2: each writer returns the first error of w.
func TestWritersReturnTheWritersError(t *testing.T) {
	errOut := errors.New("the output failed")
	for _, tc := range []struct {
		name  string
		write func(io.Writer) error
	}{
		{"WriteLatencyHeader", func(w io.Writer) error { return measure.WriteLatencyHeader(w, 5) }},
		{"WriteSwapHeader", func(w io.Writer) error { return measure.WriteSwapHeader(w, 5) }},
		{"WriteLatencyRow", func(w io.Writer) error {
			return measure.WriteLatencyRow(w, measure.Row{Op: "put", Size: 1, Errors: 1, FirstErr: "x"})
		}},
		{"WriteO4 judged", func(w io.Writer) error {
			return measure.WriteO4(w, measure.O4{Small: 1, Large: 1, SmallOK: true, LargeOK: true})
		}},
		{"WriteO4 not judged", func(w io.Writer) error { return measure.WriteO4(w, measure.O4{}) }},
		{"WriteThroughputHeader", func(w io.Writer) error {
			return measure.WriteThroughputHeader(w, measure.DefaultPlan())
		}},
		{"WriteStep", func(w io.Writer) error {
			return measure.WriteStep(w, measure.Step{Op: "put", Size: 1, Parallel: 1, Errors: 1, FirstErr: "x"})
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			full := render(t, tc.write)
			if full == "" {
				t.Fatal("the writer wrote nothing")
			}
			if err := tc.write(&limitWriter{err: errOut}); !errors.Is(err, errOut) {
				t.Errorf("every write fails: error %v, want %v", err, errOut)
			}
			if err := tc.write(&limitWriter{limit: len(full) - 1, err: errOut}); !errors.Is(err, errOut) {
				t.Errorf("the last byte fails: error %v, want %v", err, errOut)
			}
			if err := tc.write(&failOnceWriter{err: errOut}); !errors.Is(err, errOut) {
				t.Errorf("only the first write fails: error %v, want %v", err, errOut)
			}
		})
	}
}

// §6: Escape.
func TestEscape(t *testing.T) {
	var printable strings.Builder
	for c := byte(0x20); c <= 0x7E; c++ {
		printable.WriteByte(c)
	}
	for in, want := range map[string]string{
		"":                   "",
		printable.String():   printable.String(),
		"a\nb\tc":            `a\nb\tc`,
		"\x00\x1b[31m\x7f":   `\x00\x1b[31m\x7f`,
		"\u0162":             `\u0162`,
		"\u009b":             `\u009b`,
		"\U0010FFFF":         `\U0010ffff`,
		"a\xffb\xc5":         `a\xffb\xc5`,
		"say \"\u0162\" \\n": `say "\u0162" \n`,
	} {
		if got := measure.Escape(in); got != want {
			t.Errorf("Escape(%q) = %q, want %q", in, got, want)
		}
	}
	var all []byte
	for c := range 256 {
		all = append(all, byte(c))
	}
	got := measure.Escape(string(all) + "\u0162\u2028\U0001F600")
	if len(got) <= len(all) {
		t.Errorf("Escape of every byte has %d bytes, want more than %d", len(got), len(all))
	}
	for i := range len(got) {
		if got[i] < 0x20 || got[i] > 0x7E {
			t.Errorf("Escape returned byte %#x at %d", got[i], i)
		}
	}
}

// §6: CheckBucket and ForeignObjectError.
func TestCheckBucket(t *testing.T) {
	const (
		own   = "strata-measure/20261222T131448Z-0a1b2c3d/latency/4096/0"
		bound = "strata-measure/\U0010FFFF"
	)
	calls := []call{
		{method: "List", max: 1},
		{method: "List", after: bound, max: 1},
	}
	for _, tc := range []struct {
		name    string
		keys    []string
		calls   int
		earlier bool
		foreign string // "" if the bucket is accepted
		quoted  string
	}{
		{"empty", nil, 1, false, "", ""},
		{"only its own keys", []string{own, own + "1", "strata-measure/z"}, 2, true, "", ""},
		{"a first key", []string{"a", own}, 1, false, "a", `"a"`},
		{"alone, just after", []string{"strata-measure0"}, 1, false, "strata-measure0", `"strata-measure0"`},
		{"just after its own", []string{own, "strata-measure0"}, 2, false, "strata-measure0", `"strata-measure0"`},
		{"far after its own", []string{own, "zzz"}, 2, false, "zzz", `"zzz"`},
		{"a control character", []string{"a\x1b\nb"}, 1, false, "a\x1b\nb", `"a\x1b\nb"`},
		{"U+10FFFF under the prefix", []string{bound + "x"}, 2, false, bound + "x", `"strata-measure/\U0010ffffx"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			st := newFake(tc.keys...)
			earlier, err := measure.CheckBucket(context.Background(), st)
			if earlier != tc.earlier {
				t.Errorf("earlier = %t, want %t", earlier, tc.earlier)
			}
			if tc.foreign == "" {
				if err != nil {
					t.Errorf("error %v, want nil", err)
				}
			} else {
				var foreign *measure.ForeignObjectError
				if !errors.As(err, &foreign) {
					t.Fatalf("error %v, want a *ForeignObjectError", err)
				}
				if foreign.Key != tc.foreign {
					t.Errorf("Key = %q, want %q", foreign.Key, tc.foreign)
				}
				want := "the bucket holds " + tc.quoted +
					", which is not under strata-measure/; use a bucket made for strata-measure"
				if err.Error() != want {
					t.Errorf("Error() = %q, want %q", err.Error(), want)
				}
			}
			if got := st.snapshot(); !slices.Equal(got, calls[:tc.calls]) {
				t.Errorf("calls %+v, want %+v", got, calls[:tc.calls])
			}
		})
	}

	for i, name := range []string{"the first List fails", "the second List fails"} {
		t.Run(name, func(t *testing.T) {
			cause := errors.New("denied")
			st := newFake(own)
			st.hook = func(_ context.Context, n int, _ call) error {
				if n == i {
					return cause
				}
				return nil
			}
			_, err := measure.CheckBucket(context.Background(), st)
			if !errors.Is(err, cause) {
				t.Fatalf("error %v, want one that wraps %v", err, cause)
			}
			if want := "listing the bucket: denied"; err.Error() != want {
				t.Errorf("Error() = %q, want %q", err.Error(), want)
			}
			if got := len(st.snapshot()); got != i+1 {
				t.Errorf("%d calls, want %d", got, i+1)
			}
		})
	}
}

// §6: NewRunPrefix.
func TestNewRunPrefix(t *testing.T) {
	now := time.Date(2026, 12, 22, 1, 14, 48, 999, time.FixedZone("east", 2*60*60))
	got, err := measure.NewRunPrefix(now, bytes.NewReader([]byte{0x0a, 0x1b, 0x2c, 0x3d, 0xff}))
	if want := "strata-measure/20261221T231448Z-0a1b2c3d/"; err != nil || got != want {
		t.Errorf("NewRunPrefix = %q, %v; want %q, nil", got, err, want)
	}
	form := regexp.MustCompile(`^strata-measure/[0-9]{8}T[0-9]{6}Z-[0-9a-f]{8}/$`)
	if got, err := measure.NewRunPrefix(time.Now(), &zeroReader{}); err != nil || !form.MatchString(got) {
		t.Errorf("NewRunPrefix = %q, %v; want a match of %s, nil", got, err, form)
	}
	if got, err := measure.NewRunPrefix(now, failReader{errors.New("no entropy")}); err == nil {
		t.Errorf("with a failing reader: %q, nil; want an error", got)
	}
	if got, err := measure.NewRunPrefix(now, bytes.NewReader([]byte{1, 2, 3})); err == nil {
		t.Errorf("with a reader of 3 bytes: %q, nil; want an error", got)
	}
}

// wantBody is §7.3's body, written from its definition and not from the package.
func wantBody(key [32]byte, n uint64, size int) []byte {
	seed := key
	binary.BigEndian.PutUint64(seed[24:], binary.BigEndian.Uint64(key[24:])^n)
	b := make([]byte, size)
	_, _ = rand.NewChaCha8(seed).Read(b)
	return b
}

// §6 and §7.3: BodySeed.
func TestBodySeed(t *testing.T) {
	var key [32]byte
	for i := range key {
		key[i] = byte(i)
	}
	want := key
	copy(want[24:], []byte{24 ^ 1, 25 ^ 2, 26 ^ 3, 27 ^ 4, 28 ^ 5, 29 ^ 6, 30 ^ 7, 31 ^ 8})
	if got := measure.BodySeed(key, 0x0102030405060708); got != want {
		t.Errorf("BodySeed = %v, want %v", got, want)
	}
	if got := measure.BodySeed(key, 0); got != key {
		t.Errorf("BodySeed(key, 0) = %v, want the key", got)
	}
}

// §6 and §7.3: Body.
func TestBody(t *testing.T) {
	key := [32]byte{1, 2, 3, 31: 9}
	for _, size := range []int{1, 7, 4096, 65537} {
		for _, n := range []uint64{1, 2, 1 << 40} {
			if got := measure.Body(key, n, int64(size)); !bytes.Equal(got, wantBody(key, n, size)) {
				t.Errorf("Body(key, %d, %d) has %d bytes that differ from the ChaCha8 stream", n, size, len(got))
			}
		}
	}
	a, b := measure.Body(key, 1, 4096), measure.Body(key, 1, 4096)
	clear(a)
	if !bytes.Equal(b, wantBody(key, 1, 4096)) {
		t.Error("two calls of Body share memory")
	}
	if bytes.Equal(b, measure.Body(key, 2, 4096)) {
		t.Error("Body gives the same bytes for n 1 and n 2")
	}
}

// §6, the table of Validate.
func TestValidate(t *testing.T) {
	base := func() measure.Plan {
		return measure.Plan{LatencySizes: []int64{4096}, Samples: 1, ThroughputSizes: []int64{1024, 2048, 512},
			Parallel: []int{1, 2}, StepTime: time.Second, StepBytes: 2048,
			Swaps: 2, SwapSize: 5100, PointPuts: []int{1, 7}, PointSize: 1024}
	}
	const (
		latency    = measure.ProbeLatency
		throughput = measure.ProbeThroughput
		all        = measure.ProbeAll
		swap       = measure.ProbeSwap
	)
	every := []measure.Probes{latency, throughput, all, swap, all | swap}
	withSwap := []measure.Probes{swap, latency | swap, all | swap}
	withoutSwap := []measure.Probes{latency, throughput, all}
	for _, tc := range []struct {
		name   string
		change func(*measure.Plan)
		field  string // that the error names
		refuse []measure.Probes
		accept []measure.Probes
	}{
		{"unchanged", func(*measure.Plan) {}, "", nil, every},
		{"latency size 0", func(p *measure.Plan) { p.LatencySizes = []int64{4096, 0} }, "LatencySizes", every, nil},
		{"throughput size 0", func(p *measure.Plan) { p.ThroughputSizes = []int64{0, 1024} }, "ThroughputSizes", every, nil},
		{"sizes 1", func(p *measure.Plan) {
			p.LatencySizes, p.ThroughputSizes, p.StepBytes = []int64{1}, []int64{1}, 1
		}, "", nil, every},
		{"Samples 0", func(p *measure.Plan) { p.Samples = 0 }, "Samples", every, nil},
		{"Parallel 0", func(p *measure.Plan) { p.Parallel = []int{1, 0} }, "Parallel", every, nil},
		{"StepTime 0", func(p *measure.Plan) { p.StepTime = 0 }, "StepTime", every, nil},
		{"StepTime below 0", func(p *measure.Plan) { p.StepTime = -1 }, "StepTime", every, nil},
		{"StepBytes below the largest size", func(p *measure.Plan) { p.StepBytes = 2047 }, "StepBytes", every, nil},
		{"StepBytes below 0, no sizes", func(p *measure.Plan) {
			p.ThroughputSizes, p.StepBytes = nil, -1
		}, "StepBytes", []measure.Probes{latency, swap}, nil},
		{"StepBytes 0, no sizes", func(p *measure.Plan) {
			p.ThroughputSizes, p.StepBytes = nil, 0
		}, "", nil, []measure.Probes{latency, swap}},
		{"no LatencySizes", func(p *measure.Plan) { p.LatencySizes = nil }, "LatencySizes",
			[]measure.Probes{latency, all}, []measure.Probes{throughput, swap}},
		{"no ThroughputSizes", func(p *measure.Plan) { p.ThroughputSizes = nil }, "ThroughputSizes",
			[]measure.Probes{throughput, all}, []measure.Probes{latency, swap}},
		{"no Parallel", func(p *measure.Plan) { p.Parallel = nil }, "Parallel",
			[]measure.Probes{throughput, all}, []measure.Probes{latency, swap}},
		{"Swaps 0", func(p *measure.Plan) { p.Swaps = 0 }, "Swaps", withSwap, withoutSwap},
		{"Swaps below 0", func(p *measure.Plan) { p.Swaps = -1 }, "Swaps", withSwap, withoutSwap},
		{"SwapSize 0", func(p *measure.Plan) { p.SwapSize = 0 }, "SwapSize", withSwap, withoutSwap},
		{"PointPuts 0", func(p *measure.Plan) { p.PointPuts = []int{1, 0} }, "PointPuts", withSwap, withoutSwap},
		{"PointSize 0", func(p *measure.Plan) { p.PointSize = 0 }, "PointSize", withSwap, withoutSwap},
		{"PointSize 0, no PointPuts", func(p *measure.Plan) {
			p.PointPuts, p.PointSize = nil, 0
		}, "PointSize", withSwap, withoutSwap},
		{"no PointPuts", func(p *measure.Plan) { p.PointPuts = nil }, "", nil, every},
		{"the fields of the swap probe 1", func(p *measure.Plan) {
			p.Swaps, p.SwapSize, p.PointPuts, p.PointSize = 1, 1, []int{1}, 1
		}, "", nil, every},
		// Nothing says which of the fields the error names here.
		{"no field of the swap probe", func(p *measure.Plan) {
			p.Swaps, p.SwapSize, p.PointPuts, p.PointSize = 0, 0, nil, 0
		}, "", withSwap, withoutSwap},
	} {
		t.Run(tc.name, func(t *testing.T) {
			plan := base()
			tc.change(&plan)
			for _, probes := range tc.refuse {
				if err := plan.Validate(probes); err == nil || !strings.Contains(err.Error(), tc.field) {
					t.Errorf("Validate(%d) = %v, want an error that names %s", probes, err, tc.field)
				}
			}
			for _, probes := range tc.accept {
				if err := plan.Validate(probes); err != nil {
					t.Errorf("Validate(%d) = %v, want nil", probes, err)
				}
			}
		})
	}
}
