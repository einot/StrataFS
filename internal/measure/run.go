package measure

// Run and its two probes.
//
// Spec: docs/strata-measure.md;
// docs/adr/0063-the-block-layer-checks-every-fetch-bounds-what-it-holds-and-decides-every-upload.md §13

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"strata/internal/store"
)

// The failures that have no error of the store's.
var (
	errAbsentHead = errors.New("head of an absent key succeeded")
	errNoObject   = errors.New("no object of this size was stored")
)

// Run validates c, then runs the selected probes and writes their sections to c.Out as
// each row or step ends. It returns what it measured. If ctx ends, it starts no further
// request and returns the report so far with an error for which errors.Is(err, ctx.Err())
// holds. If a write to c.Out fails, it returns the writer's error instead, also when ctx
// has ended. Before any request it refuses: a nil Store or Out; a Prefix that does not
// begin with RootPrefix, end with "/", and hold more than RootPrefix; an invalid Plan;
// Probes that is 0 or holds a bit outside ProbeAll.
// After those checks and before any request, it reads the 32-byte run key from Rand with
// io.ReadFull. If that read fails, it returns the error and makes no request.
func Run(ctx context.Context, c Config) (Report, error) {
	if err := c.validate(); err != nil {
		return Report{}, err
	}
	if c.Clock == nil {
		c.Clock = time.Now
	}
	if c.Rand == nil {
		c.Rand = rand.Reader
	}
	if c.CPU == nil {
		c.CPU = ProcessCPU
	}

	r := &runner{Config: c}
	if _, err := io.ReadFull(c.Rand, r.key[:]); err != nil {
		return Report{}, err
	}
	var err error
	if c.Probes&ProbeLatency != 0 {
		err = r.latency(ctx)
	}
	if err == nil && c.Probes&ProbeThroughput != 0 {
		err = r.throughput(ctx)
	}
	if err == nil {
		// ctx can end during the last request of all.
		err = ctx.Err()
	}
	return r.report, err
}

// validate makes Run's checks, which come before the run key and any request.
func (c Config) validate() error {
	switch {
	case c.Store == nil:
		return errors.New("measure: Store is nil")
	case c.Out == nil:
		return errors.New("measure: Out is nil")
	case !strings.HasPrefix(c.Prefix, RootPrefix) || !strings.HasSuffix(c.Prefix, "/") || c.Prefix == RootPrefix:
		return fmt.Errorf("measure: Prefix %q is not of the form %sRUN/", c.Prefix, RootPrefix)
	case c.Probes == 0:
		return errors.New("measure: Probes selects no probe")
	case c.Probes&^ProbeAll != 0:
		return fmt.Errorf("measure: Probes %#x holds a bit outside ProbeAll", uint8(c.Probes))
	}
	return c.Plan.Validate(c.Probes)
}

// runner is one call of Run.
type runner struct {
	Config
	key    [32]byte      // the run key
	puts   atomic.Uint64 // the sequence number of the last Put
	report Report
}

// nextPut takes the sequence number of a Put and returns it with that Put's
// body. The caller always makes the Put, or the numbers would have a gap.
//
// The body is allocated for that Put alone and never reused: net/http can
// still read it after Put has returned, and nothing says when it is done.
func (r *runner) nextPut(size int64) (n uint64, body []byte) {
	n = r.puts.Add(1)
	return n, Body(r.key, n, size)
}

// get reads key, which holds size bytes.
func (r *runner) get(ctx context.Context, key string, size int64) error {
	data, err := r.Store.Get(store.WithMaxBytes(ctx, size), key)
	if err != nil {
		return err
	}
	if got := int64(len(data)); got != size {
		return fmt.Errorf("get returned %d bytes, want %d", got, size)
	}
	return nil
}

// latency runs the latency probe.
func (r *runner) latency(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	// Opens a connection, so that the first sample does not pay for it.
	_, _ = r.Store.Head(ctx, r.Prefix+"latency/warmup")
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := WriteLatencyHeader(r.Out, r.Plan.Samples); err != nil {
		return err
	}
	for _, size := range r.Plan.LatencySizes {
		if err := r.latencyRows(ctx, size); err != nil {
			return err
		}
	}
	r.report.O4 = JudgeO4(r.report.Latency)
	return WriteO4(r.Out, r.report.O4)
}

// latencyRows runs the five rows of one size.
func (r *runner) latencyRows(ctx context.Context, size int64) error {
	keys := make([]string, r.Plan.Samples)

	// Each prepare does what is not to be timed, the making of a body above
	// all, and returns request i.
	for _, row := range []struct {
		op      string
		prepare func(i int) func() error
	}{
		{"put", func(i int) func() error {
			n, body := r.nextPut(size)
			// Named by n, so that a size that is listed twice still gets new keys.
			keys[i] = fmt.Sprintf("%slatency/%d/%d", r.Prefix, size, n)
			return func() error { return r.Store.Put(ctx, keys[i], body) }
		}},
		{"put-over", func(i int) func() error {
			_, body := r.nextPut(size)
			return func() error { return r.Store.Put(ctx, keys[i], body) }
		}},
		{"head", func(i int) func() error {
			return func() error {
				info, err := r.Store.Head(ctx, keys[i])
				if err != nil {
					return err
				}
				if info.Size != size {
					return fmt.Errorf("head returned size %d, want %d", info.Size, size)
				}
				return nil
			}
		}},
		{"head-absent", func(i int) func() error {
			key := fmt.Sprintf("%slatency/%d/absent/%d", r.Prefix, size, i)
			return func() error {
				_, err := r.Store.Head(ctx, key)
				if err == nil {
					return errAbsentHead
				}
				if errors.Is(err, store.ErrNotFound) {
					return nil
				}
				return err
			}
		}},
		{"get", func(i int) func() error {
			return func() error { return r.get(ctx, keys[i], size) }
		}},
	} {
		if err := r.latencyRow(ctx, row.op, size, row.prepare); err != nil {
			return err
		}
	}
	return nil
}

// latencyRow runs and writes one row. A row that ctx cuts short is neither
// written nor reported: one that ctx ends before all its requests are made, or
// one with a request that fails (§7.5) when ctx has ended. If ctx ends during
// the last request and that request is OK, the row is finished.
func (r *runner) latencyRow(ctx context.Context, op string, size int64, prepare func(i int) func() error) error {
	row := Row{Op: op, Size: size}
	for i := range r.Plan.Samples {
		if err := ctx.Err(); err != nil {
			return err
		}
		request := prepare(i)
		start := r.Clock()
		err := request()
		took := r.Clock().Sub(start)
		if err != nil {
			// The end of ctx most likely broke the request off, so its error
			// says nothing about the store.
			if ctxErr := ctx.Err(); ctxErr != nil {
				return ctxErr
			}
			if row.Errors == 0 {
				row.FirstErr = err.Error()
			}
			row.Errors++
			continue
		}
		row.OK++
		row.Samples = append(row.Samples, took)
	}
	r.report.Latency = append(r.report.Latency, row)
	return WriteLatencyRow(r.Out, row)
}

// pool holds the keys that the put steps of one size stored, for its get steps.
type pool struct {
	mu   sync.Mutex // guards keys during the put steps; the get steps only read them
	keys []string

	reads atomic.Uint64 // the get steps' cursor, which goes on from step to step
}

func (p *pool) add(key string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.keys = append(p.keys, key)
}

// next returns the key to read next, and false if no key was stored. It reads
// every key once before it returns to the first.
func (p *pool) next() (string, bool) {
	if len(p.keys) == 0 {
		return "", false
	}
	i := p.reads.Add(1) - 1
	return p.keys[i%uint64(len(p.keys))], true
}

// throughput runs the throughput probe.
func (r *runner) throughput(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := WriteThroughputHeader(r.Out, r.Plan); err != nil {
		return err
	}
	for _, size := range r.Plan.ThroughputSizes {
		stored := new(pool)
		put := func() error {
			n, body := r.nextPut(size)
			key := fmt.Sprintf("%sthroughput/%d/%d", r.Prefix, size, n)
			if err := r.Store.Put(ctx, key, body); err != nil {
				return err
			}
			stored.add(key)
			return nil
		}
		get := func() error {
			key, ok := stored.next()
			if !ok {
				return errNoObject
			}
			return r.get(ctx, key, size)
		}
		for _, parallel := range r.Plan.Parallel {
			if err := r.step(ctx, "put", size, parallel, put); err != nil {
				return err
			}
		}
		for _, parallel := range r.Plan.Parallel {
			if err := r.step(ctx, "get", size, parallel, get); err != nil {
				return err
			}
		}
	}
	return nil
}

// tally is what one worker of a step counted.
type tally struct {
	ok, errors  int
	interrupted bool // it stopped because ctx ended
}

// step runs and writes one step. A step that ctx cuts short is neither written
// nor reported.
func (r *runner) step(ctx context.Context, op string, size int64, parallel int, request func() error) error {
	s := Step{Op: op, Size: size, Parallel: parallel, Procs: runtime.GOMAXPROCS(0)}

	var left atomic.Int64 // of StepBytes, for all the workers together
	left.Store(r.Plan.StepBytes)
	claim := func() bool {
		for {
			n := left.Load()
			if n < size {
				return false
			}
			if left.CompareAndSwap(n, n-size) {
				return true
			}
		}
	}

	var first sync.Once // sets s.FirstErr
	tallies := make([]tally, parallel)
	var workers sync.WaitGroup
	workers.Add(parallel)

	cpuStart, startKnown := r.CPU()
	start := r.Clock()
	for i := range tallies {
		go func() {
			defer workers.Done()
			var t tally
			defer func() { tallies[i] = t }()
			for {
				if ctx.Err() != nil {
					t.interrupted = true
					return
				}
				// StepTime is only looked at here, between requests, so it never
				// cuts one short.
				if r.Clock().Sub(start) >= r.Plan.StepTime || !claim() {
					return
				}
				if err := request(); err != nil {
					t.errors++
					first.Do(func() { s.FirstErr = err.Error() })
					continue
				}
				t.ok++
			}
		}()
	}
	workers.Wait()
	s.Elapsed = r.Clock().Sub(start)
	cpuEnd, endKnown := r.CPU()
	if startKnown && endKnown {
		s.CPU, s.CPUKnown = cpuEnd-cpuStart, true
	}

	for _, t := range tallies {
		if t.interrupted {
			return ctx.Err()
		}
		s.OK += t.ok
		s.Errors += t.errors
	}
	r.report.Throughput = append(r.report.Throughput, s)
	return WriteStep(r.Out, s)
}
