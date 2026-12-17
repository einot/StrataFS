package main

// Clean-room tests for the mount's logger and its limit, issue #208, written
// without reading the implementation, from
// docs/adr/0055-each-log-message-is-limited-to-a-burst-of-10-then-one-every-5-s.md
// sections 1 (what is limited), 2 (the limit), 3 (dropped=N) and 5 (newLogger
// and newLoggerWithClock), with the test ids D1 and D2 of its section 8. The
// MOUNT calls are built as msCallPath in internal/nfs/mount_stateless_test.go
// builds them.

import (
	"bytes"
	"context"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"strata/internal/nfs"
	"strata/internal/sunrpc"
	"strata/internal/xdr"
)

// RFC 1813 Appendix I procedure numbers.
const (
	lrProcMnt  uint32 = 1
	lrProcUmnt uint32 = 3
)

// lrClock is a clock the test moves.
type lrClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *lrClock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *lrClock) advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

// lrCall calls proc on m with path as its only argument and fails the test if
// the call returns an error.
func lrCall(t *testing.T, m *nfs.MountServer, proc uint32, path string) {
	t.Helper()
	args := xdr.NewWriter()
	args.String(path)
	w := xdr.NewWriter()
	cred := sunrpc.Cred{UID: 501, GID: 20, Machine: "lr-client"}
	if err := m.Call(context.Background(), proc, cred, xdr.NewReader(args.Bytes()), w); err != nil {
		t.Fatalf("MOUNT procedure %d of %q: error = %v, want nil", proc, path, err)
	}
}

// lrLines returns the lines written to buf.
func lrLines(buf *bytes.Buffer) []string {
	s := buf.String()
	if s == "" {
		return nil
	}
	return strings.Split(strings.TrimSuffix(s, "\n"), "\n")
}

// lrCount returns how many lines hold text.
func lrCount(lines []string, text string) int {
	n := 0
	for _, line := range lines {
		if strings.Contains(line, text) {
			n++
		}
	}
	return n
}

// TestMountFloodIsLimited is D1, the done-when test of ADR 0055 (sections 1, 2
// and 3), through the real wiring: newLoggerWithClock and a MountServer answer
// 1000 MNT and 1000 UMNT calls at one instant with 10 records of each message,
// and at 5 s one more MNT writes a record with dropped=990.
func TestMountFloodIsLimited(t *testing.T) {
	var buf bytes.Buffer
	clock := &lrClock{t: time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)}
	log := newLoggerWithClock(&buf, slog.LevelInfo, clock.now)
	m := nfs.NewMountServer(nil, "/", log)

	for range 1000 {
		lrCall(t, m, lrProcMnt, "/nope")
		lrCall(t, m, lrProcUmnt, "/")
	}

	lines := lrLines(&buf)
	if n := lrCount(lines, `msg="mount refused for unknown export"`); n != 10 {
		t.Errorf("1000 MNT calls of /nope at one instant wrote %d records of mount refused for unknown export, "+
			"want 10: a burst of 10 for each message (ADR 0055 section 2)", n)
	}
	unmounted := 0
	for _, line := range lines {
		if slices.Contains(strings.Fields(line), "msg=unmounted") {
			unmounted++
		}
	}
	if unmounted != 10 {
		t.Errorf("1000 UMNT calls at one instant wrote %d records of unmounted, want 10: a burst of 10 for "+
			"each message (ADR 0055 section 2)", unmounted)
	}
	if len(lines) != 20 {
		t.Fatalf("2000 MOUNT calls at one instant wrote %d lines, want 20 (ADR 0055 section 1): %q", len(lines),
			lines)
	}

	clock.advance(5 * time.Second)
	lrCall(t, m, lrProcMnt, "/nope")
	lines = lrLines(&buf)
	if len(lines) != 21 {
		t.Fatalf("one more MNT at 5 s left %d lines, want 21: one token is refilled each 5 s (ADR 0055 "+
			"section 2)", len(lines))
	}
	last := lines[20]
	if !strings.Contains(last, `msg="mount refused for unknown export"`) {
		t.Errorf("the line at 5 s is not a record of mount refused for unknown export: %q", last)
	}
	if !slices.Contains(strings.Fields(last), "dropped=990") {
		t.Errorf("the record at 5 s has no field dropped=990: it reports the MNT records dropped since that "+
			"message was last written (ADR 0055 section 3): %q", last)
	}
}

// TestNewLoggerUsesRealClockAndLevel is D2 (ADR 0055 sections 1 and 5):
// newLogger limits with the real clock, and keeps the level it is given.
func TestNewLoggerUsesRealClockAndLevel(t *testing.T) {
	t.Run("the limit with the real clock", func(t *testing.T) {
		var buf bytes.Buffer
		m := nfs.NewMountServer(nil, "/", newLogger(&buf, slog.LevelInfo))
		start := time.Now()
		for range 1000 {
			lrCall(t, m, lrProcMnt, "/nope")
		}
		elapsed := time.Since(start)

		n := len(lrLines(&buf))
		most := 10 + int(elapsed/(5*time.Second)) + 1
		if n < 10 || n > most {
			t.Errorf("1000 MNT calls in %v wrote %d lines, want at least 10 and at most %d: newLogger puts the "+
				"limit on time.Now (ADR 0055 section 5)", elapsed, n, most)
		}
	})

	t.Run("Debug is not written at Info", func(t *testing.T) {
		var buf bytes.Buffer
		newLogger(&buf, slog.LevelInfo).Debug("lr-debug")
		if buf.Len() != 0 {
			t.Errorf("a Debug record at level Info wrote %q, want nothing: the level comes first (ADR 0055 "+
				"section 1)", buf.String())
		}
	})

	t.Run("Debug is written at Debug", func(t *testing.T) {
		var buf bytes.Buffer
		newLogger(&buf, slog.LevelDebug).Debug("lr-debug")
		lines := lrLines(&buf)
		if len(lines) != 1 || !slices.Contains(strings.Fields(lines[0]), "msg=lr-debug") {
			t.Errorf("a Debug record at level Debug wrote %q, want one line with msg=lr-debug: newLogger "+
				"keeps the level it is given (ADR 0055 section 5)", lines)
		}
	})
}
