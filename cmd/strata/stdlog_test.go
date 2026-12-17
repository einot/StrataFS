package main

// Tests for routeStdLog: each line that Go's standard logger writes becomes
// one Warn record of strata's log that names the source file and line and
// shows none of the line's text (ADR 0059 §1, §2). The tests are those of
// ADR 0059 §6, S1 to S4.
//
// No test here calls t.Parallel, because the standard logger is global to the
// process. Each test registers restore with t.Cleanup and puts back every
// setting of the standard logger that it changes itself. Every wait is 5 s or
// less.

import (
	"bufio"
	"bytes"
	"context"
	"io"
	"log"
	"log/slog"
	"net"
	"os"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"strata/internal/store"
)

// s059Message is the pinned message of ADR 0059 §2.
const s059Message = "a Go library wrote a log line, which is not shown"

// s059SourceRE is the form of a source that names a file and line (S1).
var s059SourceRE = regexp.MustCompile(`^[A-Za-z0-9_.-]+\.go:[0-9]+$`)

// s059Record is one record that s059Handler captured.
type s059Record struct {
	level slog.Level
	msg   string
	attrs []slog.Attr
}

// s059Store holds captured records. It is safe for concurrent use, because in
// S1 the transport's read loop, not the test's goroutine, writes the record.
type s059Store struct {
	mu   sync.Mutex
	recs []s059Record
}

func (s *s059Store) snapshot() []s059Record {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]s059Record, len(s.recs))
	copy(out, s.recs)
	return out
}

func (s *s059Store) len() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.recs)
}

// s059Handler is a slog.Handler that captures every record into a store.
type s059Handler struct {
	store *s059Store
	attrs []slog.Attr
}

func (h *s059Handler) Enabled(context.Context, slog.Level) bool { return true }

func (h *s059Handler) Handle(_ context.Context, r slog.Record) error {
	attrs := make([]slog.Attr, 0, len(h.attrs)+r.NumAttrs())
	attrs = append(attrs, h.attrs...)
	r.Attrs(func(a slog.Attr) bool {
		attrs = append(attrs, a)
		return true
	})
	h.store.mu.Lock()
	h.store.recs = append(h.store.recs, s059Record{level: r.Level, msg: r.Message, attrs: attrs})
	h.store.mu.Unlock()
	return nil
}

func (h *s059Handler) WithAttrs(as []slog.Attr) slog.Handler {
	n := make([]slog.Attr, 0, len(h.attrs)+len(as))
	n = append(n, h.attrs...)
	n = append(n, as...)
	return &s059Handler{store: h.store, attrs: n}
}

func (h *s059Handler) WithGroup(string) slog.Handler { return h }

// s059Capture returns a logger whose records go into the returned store.
func s059Capture() (*slog.Logger, *s059Store) {
	st := &s059Store{}
	return slog.New(&s059Handler{store: st}), st
}

// s059SaveStdLog records the standard logger's output, flags and prefix now,
// and puts them back when the test ends. Register it before routeStdLog so that
// its cleanup runs after restore's.
func s059SaveStdLog(t *testing.T) {
	t.Helper()
	w, flags, prefix := log.Writer(), log.Flags(), log.Prefix()
	t.Cleanup(func() {
		log.SetOutput(w)
		log.SetFlags(flags)
		log.SetPrefix(prefix)
	})
}

// s059Route routes the standard logger into lg and registers restore with
// t.Cleanup.
func s059Route(t *testing.T, lg *slog.Logger) func() {
	t.Helper()
	s059SaveStdLog(t)
	restore := routeStdLog(lg)
	if restore == nil {
		t.Fatal("routeStdLog returned a nil restore")
	}
	t.Cleanup(restore)
	return restore
}

// s059CheckRecord checks that rec has ADR 0059 §2's level, message and single
// string attribute source, and returns the value of source.
func s059CheckRecord(t *testing.T, rec s059Record) string {
	t.Helper()
	if rec.level != slog.LevelWarn {
		t.Errorf("record level = %v, want %v", rec.level, slog.LevelWarn)
	}
	if rec.msg != s059Message {
		t.Errorf("record message = %q, want %q", rec.msg, s059Message)
	}
	if len(rec.attrs) != 1 {
		t.Fatalf("record has %d attributes (%v), want exactly one, source", len(rec.attrs), rec.attrs)
	}
	a := rec.attrs[0]
	if a.Key != "source" {
		t.Fatalf("record attribute key = %q, want %q", a.Key, "source")
	}
	if a.Value.Kind() != slog.KindString {
		t.Fatalf("source is of kind %v, want a string", a.Value.Kind())
	}
	return a.Value.String()
}

// s059CheckAbsent fails if any captured message or attribute value holds one
// of the given texts.
func s059CheckAbsent(t *testing.T, recs []s059Record, texts ...string) {
	t.Helper()
	for i, rec := range recs {
		for _, x := range texts {
			if strings.Contains(rec.msg, x) {
				t.Errorf("record %d: message %q holds %q", i, rec.msg, x)
			}
			for _, a := range rec.attrs {
				if v := a.Value.String(); strings.Contains(v, x) {
					t.Errorf("record %d: attribute %s=%q holds %q", i, a.Key, v, x)
				}
				if strings.Contains(a.Key, x) {
					t.Errorf("record %d: attribute key %q holds %q", i, a.Key, x)
				}
			}
		}
	}
}

// S1. The done-when test of #233: bytes that an S3 server sends on an idle
// connection do not reach standard error as they are (ADR 0059 §6, S1).
func TestRouteStdLogUnsolicitedIdleBytes(t *testing.T) {
	const (
		marker = "S1MARKER-q7Zp"
		token  = "S1SESSIONTOKEN-k3Wv9"
	)
	// The bytes sent on the idle connection. They do not start with "HTTP/1.".
	unsolicited := marker + "\x1b" + token + "\r\n"
	if strings.HasPrefix(unsolicited, "HTTP/1.") {
		t.Fatal("test setup: the unsolicited bytes start with HTTP/1.")
	}

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	done := make(chan struct{})
	var wg sync.WaitGroup
	var connsMu sync.Mutex
	var conns []net.Conn
	t.Cleanup(func() {
		close(done)
		ln.Close()
		connsMu.Lock()
		for _, c := range conns {
			c.Close()
		}
		connsMu.Unlock()
		wg.Wait()
	})

	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			connsMu.Lock()
			conns = append(conns, c)
			connsMu.Unlock()
			wg.Add(1)
			go func(c net.Conn) {
				defer wg.Done()
				defer c.Close()
				br := bufio.NewReader(c)
				for {
					// Read the request headers up to \r\n\r\n.
					contentLength := int64(0)
					for {
						line, err := br.ReadString('\n')
						if err != nil {
							return
						}
						if line == "\r\n" {
							break
						}
						name, value, ok := strings.Cut(line, ":")
						if ok && strings.EqualFold(strings.TrimSpace(name), "Content-Length") {
							n, err := strconv.ParseInt(strings.TrimSpace(value), 10, 64)
							if err != nil {
								return
							}
							contentLength = n
						}
					}
					// Read the body by its Content-Length.
					if _, err := io.CopyN(io.Discard, br, contentLength); err != nil {
						return
					}
					if _, err := io.WriteString(c, "HTTP/1.1 200 OK\r\nContent-Length: 0\r\n\r\n"); err != nil {
						return
					}
					select {
					case <-done:
						return
					case <-time.After(100 * time.Millisecond):
					}
					if _, err := io.WriteString(c, unsolicited); err != nil {
						return
					}
				}
			}(c)
		}
	}()

	lg, st := s059Capture()
	s059Route(t, lg)

	if log.Writer() == os.Stderr {
		t.Error("while routed, log.Writer() is os.Stderr")
	}

	s3, err := store.NewS3(store.S3Config{
		Endpoint: "http://" + ln.Addr().String(),
		Bucket:   "b",
		Region:   "us-east-1",
		Creds: store.Credentials{
			AccessKeyID:     "AKIDS1TEST",
			SecretAccessKey: "S1SECRETKEYTEST",
			SessionToken:    token,
		},
		PathStyle: true,
		Timeout:   5 * time.Second,
	})
	if err != nil {
		t.Fatalf("NewS3: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := s3.Put(ctx, "k", []byte("data")); err != nil {
		t.Fatalf("Put: %v", err)
	}

	// Within 5 s, a record is captured.
	deadline := time.Now().Add(5 * time.Second)
	for st.len() == 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	// Give a second record, if one were made, a short time to arrive.
	time.Sleep(300 * time.Millisecond)

	recs := st.snapshot()
	if len(recs) != 1 {
		t.Fatalf("captured %d records, want exactly 1: %+v", len(recs), recs)
	}
	src := s059CheckRecord(t, recs[0])
	if !s059SourceRE.MatchString(src) {
		t.Errorf("source = %q, want a match of %s", src, s059SourceRE)
	}
	s059CheckAbsent(t, recs, marker, token, "Unsolicited")

	if log.Writer() == os.Stderr {
		t.Error("while routed, log.Writer() is os.Stderr")
	}
}

// S2. The text of a line is never shown (ADR 0059 §6, S2).
func TestRouteStdLogTextNeverShown(t *testing.T) {
	const marker = "S2MARKER-v8Rt"

	lg, st := s059Capture()
	s059Route(t, lg)

	// A log.Printf of a format that holds the marker.
	_, _, line, ok := runtime.Caller(0)
	log.Printf("x %q", marker)
	if !ok {
		t.Fatal("runtime.Caller failed")
	}
	recs := st.snapshot()
	if len(recs) != 1 {
		t.Fatalf("after log.Printf: captured %d records, want 1: %+v", len(recs), recs)
	}
	src := s059CheckRecord(t, recs[0])
	if !regexp.MustCompile(`^stdlog_test\.go:[0-9]+$`).MatchString(src) {
		t.Errorf("source = %q, want stdlog_test.go: followed by digits", src)
	}
	if want := "stdlog_test.go:" + strconv.Itoa(line+1); src != want {
		t.Errorf("source = %q, want %q", src, want)
	}
	s059CheckAbsent(t, recs, marker)

	// A line written straight to log.Writer() with no file name and line.
	for i, in := range []string{
		"no header here\n",
		"a/b.go:12: x\n",
	} {
		n, err := log.Writer().Write([]byte(in))
		if err != nil || n != len(in) {
			t.Errorf("Write(%q) = %d, %v; want %d, nil", in, n, err, len(in))
		}
		recs := st.snapshot()
		if len(recs) != i+2 {
			t.Fatalf("after Write(%q): captured %d records in all, want %d: %+v", in, len(recs), i+2, recs)
		}
		if src := s059CheckRecord(t, recs[i+1]); src != "unknown" {
			t.Errorf("Write(%q): source = %q, want %q", in, src, "unknown")
		}
	}
}

// S3. ADR 0055's limit covers the routed lines (ADR 0059 §6, S3).
func TestRouteStdLogLimitCoversRoutedLines(t *testing.T) {
	const marker = "S3MARKER-n2Bx"

	var buf bytes.Buffer
	fixed := time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)
	lg := newLoggerWithClock(&buf, slog.LevelInfo, func() time.Time { return fixed })
	s059Route(t, lg)

	for i := 0; i < 100; i++ {
		log.Print(marker)
	}

	want := `msg="` + s059Message + `"`
	got := 0
	for _, l := range strings.Split(buf.String(), "\n") {
		if strings.Contains(l, want) {
			got++
		}
	}
	if got != 10 {
		t.Errorf("buf holds %d lines with %s, want 10; buf:\n%s", got, want, buf.String())
	}
	if strings.Contains(buf.String(), marker) {
		t.Errorf("buf holds the marker %q; buf:\n%s", marker, buf.String())
	}
}

// S4. restore puts the standard logger back (ADR 0059 §6, S4).
func TestRouteStdLogRestore(t *testing.T) {
	// Step 4: put back the values that were there before step 1.
	s059SaveStdLog(t)

	// Step 1: settings of the test's own.
	var own bytes.Buffer
	const ownFlags = log.LstdFlags | log.Lmicroseconds
	const ownPrefix = "pre: "
	log.SetOutput(&own)
	log.SetFlags(ownFlags)
	log.SetPrefix(ownPrefix)

	lg, _ := s059Capture()
	restore := routeStdLog(lg)
	if restore == nil {
		t.Fatal("routeStdLog returned a nil restore")
	}
	t.Cleanup(restore)

	// Step 2: while routed.
	if got := log.Flags(); got != log.Lshortfile {
		t.Errorf("while routed, log.Flags() = %d, want log.Lshortfile (%d)", got, log.Lshortfile)
	}
	if got := log.Prefix(); got != "" {
		t.Errorf("while routed, log.Prefix() = %q, want %q", got, "")
	}
	if log.Writer() == io.Writer(&own) {
		t.Error("while routed, log.Writer() is still the test's writer")
	}

	// Step 3: after restore.
	restore()
	if log.Writer() != io.Writer(&own) {
		t.Errorf("after restore, log.Writer() = %v, want the test's writer", log.Writer())
	}
	if got := log.Flags(); got != ownFlags {
		t.Errorf("after restore, log.Flags() = %d, want %d", got, ownFlags)
	}
	if got := log.Prefix(); got != ownPrefix {
		t.Errorf("after restore, log.Prefix() = %q, want %q", got, ownPrefix)
	}
}

// S5. The bounds of the rule for source: a file name of 1 to 64 allowed bytes
// that ends in .go, then ":", then 1 to 10 ASCII digits, then ": "; otherwise
// unknown (ADR 0059 §2, Assumption 1; review item 3 of §5).
func TestRouteStdLogSourceRuleBounds(t *testing.T) {
	name64 := strings.Repeat("a", 61) + ".go"
	name65 := strings.Repeat("a", 62) + ".go"
	if len(name64) != 64 || len(name65) != 65 {
		t.Fatalf("test setup: name lengths %d and %d, want 64 and 65", len(name64), len(name65))
	}
	const digits10 = "1234567890"
	const digits11 = "12345678901"

	cases := []struct {
		line string
		want string
	}{
		{name64 + ":7: x\n", name64 + ":7"},
		{name65 + ":7: x\n", "unknown"},
		{"f.go:" + digits10 + ": x\n", "f.go:" + digits10},
		{"f.go:" + digits11 + ": x\n", "unknown"},
		{"f.go:12\n", "unknown"},
		{"f.go:12:x\n", "unknown"},
		{"f.go:: x\n", "unknown"},
		// The name ".go" is 3 bytes, each allowed, and ends in ".go", so the
		// rule as written accepts it.
		{".go:1: x\n", ".go:1"},
		{"???:0: x\n", "unknown"},
		{"f.txt:3: x\n", "unknown"},
	}

	lg, st := s059Capture()
	s059Route(t, lg)

	for i, c := range cases {
		n, err := log.Writer().Write([]byte(c.line))
		if err != nil || n != len(c.line) {
			t.Errorf("Write(%q) = %d, %v; want %d, nil", c.line, n, err, len(c.line))
		}
		recs := st.snapshot()
		if len(recs) != i+1 {
			t.Fatalf("after Write(%q): captured %d records in all, want %d: %+v", c.line, len(recs), i+1, recs)
		}
		rec := recs[i]
		if src := s059CheckRecord(t, rec); src != c.want {
			t.Errorf("Write(%q): source = %q, want %q", c.line, src, c.want)
		}
		// The text after the header, "x", is in no record.
		s059CheckAbsent(t, []s059Record{rec}, "x")
	}
}
