package main

import (
	"io"
	"log/slog"
	"time"

	"strata/internal/loglimit"
)

// newLogger is the mount's logger: a text handler on w at level, behind the
// log limit.
//
// Spec: docs/adr/0055-each-log-message-is-limited-to-a-burst-of-10-then-one-every-5-s.md §1, §5
func newLogger(w io.Writer, level slog.Level) *slog.Logger {
	return newLoggerWithClock(w, level, time.Now)
}

// newLoggerWithClock is newLogger with the limit's clock given, so that a test
// can move it.
//
// Spec: docs/adr/0055-each-log-message-is-limited-to-a-burst-of-10-then-one-every-5-s.md §1, §5
func newLoggerWithClock(w io.Writer, level slog.Level, now func() time.Time) *slog.Logger {
	return slog.New(loglimit.New(slog.NewTextHandler(w, &slog.HandlerOptions{Level: level}), now))
}
