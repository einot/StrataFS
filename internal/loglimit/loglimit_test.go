package loglimit

// Clean-room tests for the log limit, issue #208, written without reading the
// implementation, from
// docs/adr/0055-each-log-message-is-limited-to-a-burst-of-10-then-one-every-5-s.md
// sections 2 (the limit), 3 (dropped=N), 4 (the number of messages), 5 (the
// API) and 6 (how the handler behaves), with the test ids of its section 8.
//
// Every test drives the handler's clock through the now argument of New and
// never sleeps.

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// llT0 is the instant every test starts at.
var llT0 = time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)

// llClock is a clock the test moves. The mutex lets goroutines read it.
type llClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *llClock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *llClock) advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

// llNew returns the output buffer, a logger over New with a text handler at
// Info as next, and the clock, set to llT0.
func llNew() (*bytes.Buffer, *slog.Logger, *llClock) {
	buf := &bytes.Buffer{}
	next := slog.NewTextHandler(buf, &slog.HandlerOptions{Level: slog.LevelInfo})
	c := &llClock{t: llT0}
	return buf, slog.New(New(next, c.now)), c
}

// llLines returns the lines written to buf.
func llLines(buf *bytes.Buffer) []string {
	s := buf.String()
	if s == "" {
		return nil
	}
	return strings.Split(strings.TrimSuffix(s, "\n"), "\n")
}

// llHas reports whether line has the whole space-separated field.
func llHas(line, field string) bool {
	return slices.Contains(strings.Fields(line), field)
}

// llHasDropped reports whether line has any dropped= field.
func llHasDropped(line string) bool {
	for _, f := range strings.Fields(line) {
		if strings.HasPrefix(f, "dropped=") {
			return true
		}
	}
	return false
}

// llLog logs msg n times at Info.
func llLog(lg *slog.Logger, msg string, n int) {
	for range n {
		lg.Info(msg)
	}
}

// TestConstants is L0 (ADR 0055 section 5): the pinned values of the API.
func TestConstants(t *testing.T) {
	if Burst != 10 {
		t.Errorf("Burst = %d, want 10 (ADR 0055 section 5)", Burst)
	}
	if Interval != 5*time.Second {
		t.Errorf("Interval = %v, want 5s (ADR 0055 section 5)", Interval)
	}
	if MaxMessages != 1024 {
		t.Errorf("MaxMessages = %d, want 1024 (ADR 0055 section 5)", MaxMessages)
	}
}

// TestBurstOfTen is L1 (ADR 0055 section 2, rules 1 and 4, and section 3): 100
// records of one message at one instant write 10, with no dropped attribute.
func TestBurstOfTen(t *testing.T) {
	buf, lg, _ := llNew()
	llLog(lg, "ll-flood", 100)

	lines := llLines(buf)
	if len(lines) != 10 {
		t.Fatalf("100 records at one instant wrote %d lines, want 10: a new message gets a bucket of 10 "+
			"tokens (ADR 0055 section 2)", len(lines))
	}
	for i, line := range lines {
		if llHasDropped(line) {
			t.Errorf("line %d has a dropped= field, want none: no record was dropped before it (ADR 0055 "+
				"section 3): %q", i, line)
		}
	}
}

// TestOneEveryInterval is L2 (ADR 0055 section 2, rule 2, and section 3): after
// L1, a record at 5 s is written with dropped=90, a second at the same instant
// is dropped, and one at 10 s is written with dropped=1.
func TestOneEveryInterval(t *testing.T) {
	buf, lg, c := llNew()
	llLog(lg, "ll-flood", 100)
	if n := len(llLines(buf)); n != 10 {
		t.Fatalf("the burst wrote %d lines, want 10 (ADR 0055 section 2)", n)
	}

	c.advance(5 * time.Second)
	lg.Info("ll-flood")
	lines := llLines(buf)
	if len(lines) != 11 {
		t.Fatalf("a record 5 s after the burst left %d lines, want 11: one token is refilled for each "+
			"whole 5 s (ADR 0055 section 2, rule 2)", len(lines))
	}
	if !llHas(lines[10], "dropped=90") {
		t.Errorf("the record at 5 s has no field dropped=90: it reports the 90 records dropped since the "+
			"message was last written (ADR 0055 section 3): %q", lines[10])
	}

	lg.Info("ll-flood")
	if n := len(llLines(buf)); n != 11 {
		t.Fatalf("a second record at 5 s left %d lines, want 11: the one refilled token is spent (ADR 0055 "+
			"section 2, rule 4)", n)
	}

	c.advance(5 * time.Second)
	lg.Info("ll-flood")
	lines = llLines(buf)
	if len(lines) != 12 {
		t.Fatalf("a record at 10 s left %d lines, want 12 (ADR 0055 section 2, rule 2)", len(lines))
	}
	if !llHas(lines[11], "dropped=1") {
		t.Errorf("the record at 10 s has no field dropped=1: the count went back to 0 when the record at "+
			"5 s carried it (ADR 0055 section 3): %q", lines[11])
	}
}

// TestBucketFillsToTenOnly is L3 (ADR 0055 section 2, rule 2): after a burst
// that empties the bucket and 100 s with no record, 20 records at one instant
// write 10.
func TestBucketFillsToTenOnly(t *testing.T) {
	buf, lg, c := llNew()
	llLog(lg, "ll-refill", 10)
	if n := len(llLines(buf)); n != 10 {
		t.Fatalf("the burst wrote %d lines, want 10 (ADR 0055 section 2)", n)
	}

	c.advance(100 * time.Second)
	llLog(lg, "ll-refill", 20)
	if n := len(llLines(buf)) - 10; n != 10 {
		t.Errorf("20 records 100 s after the bucket emptied wrote %d lines, want 10: a bucket refills up to "+
			"10 tokens only (ADR 0055 section 2, rule 2)", n)
	}
}

// TestBucketPerMessage is L4 (ADR 0055 section 2): each message has its own
// bucket, and attributes are never part of the key.
func TestBucketPerMessage(t *testing.T) {
	t.Run("another message is written while one is empty", func(t *testing.T) {
		buf, lg, _ := llNew()
		llLog(lg, "ll-a", 11)
		before := len(llLines(buf))
		if before != 10 {
			t.Fatalf("11 records of A wrote %d lines, want 10 (ADR 0055 section 2)", before)
		}
		lg.Info("ll-b")
		lines := llLines(buf)
		if len(lines) != 11 || !llHas(lines[10], "msg=ll-b") {
			t.Errorf("a record of B while A's bucket is empty: lines = %q, want B written: each message has "+
				"its own bucket (ADR 0055 section 2)", lines[before:])
		}
	})

	t.Run("attributes are no key", func(t *testing.T) {
		buf, lg, _ := llNew()
		for i := range 20 {
			lg.Info("ll-c", "path", fmt.Sprint(i))
		}
		if n := len(llLines(buf)); n != 10 {
			t.Errorf("20 records of one message with 20 values of path wrote %d lines, want 10: attributes "+
				"are never part of the key (ADR 0055 section 2)", n)
		}
	})
}

// TestCountBelongsToItsMessage is L5 (ADR 0055 section 3): after A drops
// records, the next record of B has no dropped attribute.
func TestCountBelongsToItsMessage(t *testing.T) {
	buf, lg, _ := llNew()
	llLog(lg, "ll-a", 15)
	lg.Info("ll-b")

	lines := llLines(buf)
	if len(lines) != 11 {
		t.Fatalf("15 records of A and one of B wrote %d lines, want 11 (ADR 0055 section 2)", len(lines))
	}
	if !llHas(lines[10], "msg=ll-b") {
		t.Fatalf("the last line is not B's: %q", lines[10])
	}
	if llHasDropped(lines[10]) {
		t.Errorf("B's record has a dropped= field, want none: the count is for one message only (ADR 0055 "+
			"section 3): %q", lines[10])
	}
}

// TestDerivedLoggersShareBuckets is L6 (ADR 0055 section 6): 10 records
// through a logger, then one through its With and one through its WithGroup,
// at one instant: the last two are dropped.
func TestDerivedLoggersShareBuckets(t *testing.T) {
	buf, lg, _ := llNew()
	llLog(lg, "ll-derived", 10)
	lg.With("k", 1).Info("ll-derived")
	lg.WithGroup("g").Info("ll-derived")

	if n := len(llLines(buf)); n != 10 {
		t.Errorf("10 records, then one through With and one through WithGroup, wrote %d lines, want 10: "+
			"WithAttrs and WithGroup share the buckets (ADR 0055 section 6): %q", n, llLines(buf))
	}
}

// TestLevelComesFirst is L7 (ADR 0055 sections 1 and 6): with next at Info, 100
// Debug records of a message write nothing and are not counted, so 10 Info
// records of it are then all written.
func TestLevelComesFirst(t *testing.T) {
	buf, lg, _ := llNew()
	for range 100 {
		lg.Debug("ll-level")
	}
	if n := len(llLines(buf)); n != 0 {
		t.Fatalf("100 Debug records with next at Info wrote %d lines, want 0: Enabled is next's (ADR 0055 "+
			"section 6)", n)
	}

	llLog(lg, "ll-level", 10)
	lines := llLines(buf)
	if len(lines) != 10 {
		t.Fatalf("10 Info records after 100 Debug ones wrote %d lines, want 10: a record below the level is "+
			"not counted (ADR 0055 section 1)", len(lines))
	}
	for i, line := range lines {
		if llHasDropped(line) {
			t.Errorf("line %d has a dropped= field, want none: a record below the level is not counted "+
				"(ADR 0055 section 1): %q", i, line)
		}
	}
}

// TestOverflowBucket is L8 (ADR 0055 section 4): after 1024 buckets, every new
// message shares one overflow bucket that follows sections 2 and 3, and a
// message that has a bucket keeps it.
func TestOverflowBucket(t *testing.T) {
	buf, lg, c := llNew()
	for i := range 1024 {
		lg.Info(fmt.Sprintf("ll-msg-%04d", i))
	}
	if n := len(llLines(buf)); n != 1024 {
		t.Fatalf("1024 distinct messages wrote %d lines, want 1024 (ADR 0055 section 4)", n)
	}

	for i := range 100 {
		lg.Info(fmt.Sprintf("ll-over-%03d", i))
	}
	if n := len(llLines(buf)) - 1024; n != 10 {
		t.Fatalf("100 further distinct messages at one instant wrote %d lines, want 10: past 1024 buckets "+
			"they share the overflow bucket (ADR 0055 section 4)", n)
	}

	c.advance(5 * time.Second)
	lg.Info("ll-over-new")
	lines := llLines(buf)
	if len(lines) != 1035 {
		t.Fatalf("one more new message at 5 s left %d lines, want 1035: the overflow bucket refills as "+
			"any other (ADR 0055 section 4)", len(lines))
	}
	if !llHas(lines[1034], "dropped=90") {
		t.Errorf("the new message at 5 s has no field dropped=90: the overflow bucket counts its drops as "+
			"any other (ADR 0055 section 4): %q", lines[1034])
	}

	lg.Info("ll-msg-0000")
	lines = llLines(buf)
	if len(lines) != 1036 {
		t.Fatalf("a record of a message from the first 1024 left %d lines, want 1036: a message that has a "+
			"bucket keeps it (ADR 0055 section 4)", len(lines))
	}
	if !llHas(lines[1035], "msg=ll-msg-0000") || llHasDropped(lines[1035]) {
		t.Errorf("the record of a message from the first 1024 = %q, want it with no dropped= field: it "+
			"keeps its own bucket (ADR 0055 section 4)", lines[1035])
	}
}

// TestConcurrentUse is L9 (ADR 0055 section 6): 8 goroutines each log 1000
// records of one message at one instant, and 10 are written. Run it under
// -race.
func TestConcurrentUse(t *testing.T) {
	buf, lg, _ := llNew()
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			llLog(lg, "ll-race", 1000)
		}()
	}
	wg.Wait()

	if n := len(llLines(buf)); n != 10 {
		t.Errorf("8 goroutines of 1000 records at one instant wrote %d lines, want 10: the handler is safe "+
			"for concurrent use (ADR 0055 section 6)", n)
	}
}

// llCapture is a slog.Handler that keeps a clone of every record it gets.
type llCapture struct {
	mu   sync.Mutex
	recs []slog.Record
}

func (h *llCapture) Enabled(context.Context, slog.Level) bool { return true }

func (h *llCapture) Handle(_ context.Context, r slog.Record) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.recs = append(h.recs, r.Clone())
	return nil
}

func (h *llCapture) WithAttrs([]slog.Attr) slog.Handler { return h }
func (h *llCapture) WithGroup(string) slog.Handler      { return h }

func (h *llCapture) records() []slog.Record {
	h.mu.Lock()
	defer h.mu.Unlock()
	return slices.Clone(h.recs)
}

// llAttrs returns r's attributes in order.
func llAttrs(r slog.Record) []slog.Attr {
	var attrs []slog.Attr
	r.Attrs(func(a slog.Attr) bool {
		attrs = append(attrs, a)
		return true
	})
	return attrs
}

// llSameAttrs reports whether got and want hold equal attributes in the same
// order.
func llSameAttrs(got, want []slog.Attr) bool {
	return slices.EqualFunc(got, want, func(a, b slog.Attr) bool { return a.Equal(b) })
}

// TestRecordIsKept is L10 (ADR 0055 sections 3 and 6): a written record keeps
// its time, level, message and attributes in order; dropped comes last; and
// the record given to Handle is never modified, because the handler adds
// dropped to a clone.
func TestRecordIsKept(t *testing.T) {
	capture := &llCapture{}
	c := &llClock{t: llT0}
	h := New(capture, c.now)
	ctx := context.Background()
	// The record's own time differs from the handler's clock: the handler
	// writes the record's time, not its own (ADR 0055 section 6).
	recTime := time.Date(2001, 2, 3, 4, 5, 6, 7, time.UTC)

	own := func(i int) []slog.Attr { return []slog.Attr{slog.Int("i", i), slog.String("s", "x")} }
	for i := range 10 {
		r := slog.NewRecord(recTime, slog.LevelWarn, "ll-kept", 0)
		r.AddAttrs(own(i)...)
		if err := h.Handle(ctx, r); err != nil {
			t.Fatalf("Handle of record %d = %v, want next's error, nil (ADR 0055 section 6)", i, err)
		}
	}
	recs := capture.records()
	if len(recs) != 10 {
		t.Fatalf("10 records reached next %d times, want 10 (ADR 0055 section 2)", len(recs))
	}
	for i, r := range recs {
		if !r.Time.Equal(recTime) || r.Level != slog.LevelWarn || r.Message != "ll-kept" {
			t.Errorf("written record %d = %v %v %q, want %v %v %q: the record keeps its time, level and "+
				"message (ADR 0055 section 6)", i, r.Time, r.Level, r.Message, recTime, slog.LevelWarn, "ll-kept")
		}
		if got := llAttrs(r); !llSameAttrs(got, own(i)) {
			t.Errorf("written record %d has the attributes %v, want %v in order, with no dropped (ADR 0055 "+
				"sections 3 and 6)", i, got, own(i))
		}
	}

	for i := range 5 {
		r := slog.NewRecord(recTime, slog.LevelWarn, "ll-kept", 0)
		r.AddAttrs(own(10 + i)...)
		if err := h.Handle(ctx, r); err != nil {
			t.Errorf("Handle of a dropped record = %v, want nil (ADR 0055 section 6)", err)
		}
	}
	if n := len(capture.records()); n != 10 {
		t.Fatalf("after 5 more records at one instant next got %d records, want 10 (ADR 0055 section 2)", n)
	}

	// Eight attributes, added in four calls, so that the record holds more than
	// it keeps inline and its overflow slice has spare capacity. A handler that
	// added dropped to this record rather than to a clone would write into that
	// shared capacity, and the AddAttrs below would then find it there: log/slog
	// marks that case with a !BUG attribute (record.go, AddAttrs).
	ownEight := []slog.Attr{
		slog.String("a0", "v0"), slog.String("a1", "v1"), slog.String("a2", "v2"),
		slog.String("a3", "v3"), slog.String("a4", "v4"), slog.String("a5", "v5"),
		slog.String("a6", "v6"), slog.String("a7", "v7"),
	}
	r := slog.NewRecord(recTime, slog.LevelWarn, "ll-kept", 0)
	r.AddAttrs(ownEight[:5]...)
	r.AddAttrs(ownEight[5])
	r.AddAttrs(ownEight[6])
	r.AddAttrs(ownEight[7])

	c.advance(5 * time.Second)
	if err := h.Handle(ctx, r); err != nil {
		t.Fatalf("Handle of the record at 5 s = %v, want nil (ADR 0055 section 6)", err)
	}
	recs = capture.records()
	if len(recs) != 11 {
		t.Fatalf("a record at 5 s reached next with %d records in all, want 11 (ADR 0055 section 2)", len(recs))
	}
	w := recs[10]
	if !w.Time.Equal(recTime) || w.Level != slog.LevelWarn || w.Message != "ll-kept" {
		t.Errorf("the record written after drops = %v %v %q, want %v %v %q (ADR 0055 section 6)", w.Time,
			w.Level, w.Message, recTime, slog.LevelWarn, "ll-kept")
	}
	got := llAttrs(w)
	if len(got) != len(ownEight)+1 {
		t.Fatalf("the record written after drops has the attributes %v, want its own 8 then dropped (ADR 0055 "+
			"section 3)", got)
	}
	if !llSameAttrs(got[:8], ownEight) {
		t.Errorf("the record written after drops has the attributes %v, want %v first, in order (ADR 0055 "+
			"sections 3 and 6)", got[:8], ownEight)
	}
	d := got[8]
	if d.Key != "dropped" || d.Value.Kind() != slog.KindInt64 || d.Value.Int64() != 5 {
		t.Errorf("the last attribute = %v, of kind %v, want dropped=5, of kind %v: dropped comes after the "+
			"record's own attributes (ADR 0055 section 3)", d, d.Value.Kind(), slog.KindInt64)
	}

	if got := llAttrs(r); !llSameAttrs(got, ownEight) {
		t.Errorf("the record given to Handle now has the attributes %v, want only its own %v: dropped goes on "+
			"a clone (ADR 0055 section 6)", got, ownEight)
	}
	after := slog.String("after", "y")
	r.AddAttrs(after)
	if got, want := llAttrs(r), append(slices.Clone(ownEight), after); !llSameAttrs(got, want) {
		t.Errorf("after one more AddAttrs the record given to Handle has the attributes %v, want %v: the "+
			"handler wrote into the record's shared storage rather than a clone (ADR 0055 section 6)", got, want)
	}
}

// llSetClock sets c to t, forward or back.
func llSetClock(c *llClock, t time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = t
}

// TestFullBucketResetsRefillTime is L11 (ADR 0055 section 2, rule 3), added
// after review: a full bucket sets its refill time to the time of the record,
// so the refill clock starts when the bucket first loses a token, not when the
// message was first seen.
func TestFullBucketResetsRefillTime(t *testing.T) {
	buf, lg, c := llNew()
	lg.Info("ll-anchor")
	if n := len(llLines(buf)); n != 1 {
		t.Fatalf("one record at t0 wrote %d lines, want 1 (ADR 0055 section 2, rule 1)", n)
	}

	llSetClock(c, llT0.Add(62*time.Second))
	llLog(lg, "ll-anchor", 11)
	if n := len(llLines(buf)); n != 11 {
		t.Fatalf("11 records at 62 s left %d lines, want 11: the bucket refills only up to 10 tokens and the "+
			"eleventh record is dropped (ADR 0055 section 2, rule 2)", n)
	}

	llSetClock(c, llT0.Add(65*time.Second))
	lg.Info("ll-anchor")
	if n := len(llLines(buf)); n != 11 {
		t.Fatalf("a record at 65 s left %d lines, want 11: the bucket was full at 62 s, so its refill time "+
			"became 62 s and 3 s add no token (ADR 0055 section 2, rule 3)", n)
	}

	llSetClock(c, llT0.Add(67*time.Second))
	lg.Info("ll-anchor")
	lines := llLines(buf)
	if len(lines) != 12 {
		t.Fatalf("a record at 67 s left %d lines, want 12: 5 s after the refill time of 62 s add one token "+
			"(ADR 0055 section 2, rules 2 and 3)", len(lines))
	}
	if !llHas(lines[11], "dropped=2") {
		t.Errorf("the record at 67 s has no field dropped=2: it reports the records dropped at 62 s and 65 s "+
			"(ADR 0055 section 3): %q", lines[11])
	}
}

// TestClockBehindRefillTimeAddsNoToken is L12 (ADR 0055 section 2), added
// after review: a time before the refill time adds no token.
func TestClockBehindRefillTimeAddsNoToken(t *testing.T) {
	buf, lg, c := llNew()
	llSetClock(c, llT0.Add(100*time.Second))
	llLog(lg, "ll-behind", 10)
	if n := len(llLines(buf)); n != 10 {
		t.Fatalf("10 records at 100 s wrote %d lines, want 10 (ADR 0055 section 2, rule 1)", n)
	}

	llSetClock(c, llT0)
	lg.Info("ll-behind")
	if n := len(llLines(buf)); n != 10 {
		t.Fatalf("a record with the clock 100 s back left %d lines, want 10: a time before the refill time "+
			"adds no token (ADR 0055 section 2)", n)
	}

	llSetClock(c, llT0.Add(105*time.Second))
	lg.Info("ll-behind")
	lines := llLines(buf)
	if len(lines) != 11 {
		t.Fatalf("a record at 105 s left %d lines, want 11: 5 s after the refill time of 100 s add one token "+
			"(ADR 0055 section 2, rule 2)", len(lines))
	}
	if !llHas(lines[10], "dropped=1") {
		t.Errorf("the record at 105 s has no field dropped=1: it reports the record dropped with the clock "+
			"back (ADR 0055 section 3): %q", lines[10])
	}
}
