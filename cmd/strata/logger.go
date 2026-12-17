package main

import (
	"io"
	stdlog "log"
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

// routeStdLog sends each line of the standard logger to log, as one record
// that shows none of the line's text, and returns a function that puts the
// standard logger back as it was (ADR 0059 §1, §2).
//
// Spec: docs/adr/0059-a-line-from-gos-standard-logger-becomes-a-warning-that-shows-none-of-its-text.md §1, §2
func routeStdLog(log *slog.Logger) (restore func()) {
	w, flags, prefix := stdlog.Writer(), stdlog.Flags(), stdlog.Prefix()
	stdlog.SetOutput(stdLogWriter{log: log})
	// Lshortfile alone, so that a line starts with the file and line that
	// wrote it, which is all of it that the record shows.
	stdlog.SetFlags(stdlog.Lshortfile)
	stdlog.SetPrefix("")
	return func() {
		stdlog.SetOutput(w)
		stdlog.SetFlags(flags)
		stdlog.SetPrefix(prefix)
	}
}

// stdLogWriter turns each line of the standard logger into one warning. The
// line's text can hold bytes a server sent unasked, such as net/http's report
// of an unsolicited response, so none of it reaches the record except the
// source position that the standard logger itself put in front.
type stdLogWriter struct {
	log *slog.Logger
}

func (w stdLogWriter) Write(p []byte) (int, error) {
	w.log.Warn("a Go library wrote a log line, which is not shown", "source", stdLogSource(p))
	return len(p), nil
}

// stdLogSource returns the "file.go:line" that Lshortfile puts at the start of
// p, as a new string because the log package reuses p, or "unknown" if p does
// not start with one.
func stdLogSource(p []byte) string {
	const unknown = "unknown"
	i := 0
	// One byte past the longest name is enough to tell that a name is too long.
	for i < len(p) && i <= 64 && isStdLogNameByte(p[i]) {
		i++
	}
	if i < 3 || i > 64 || string(p[i-3:i]) != ".go" {
		return unknown
	}
	if i >= len(p) || p[i] != ':' {
		return unknown
	}
	i++
	start := i
	for i < len(p) && i-start <= 10 && p[i] >= '0' && p[i] <= '9' {
		i++
	}
	if n := i - start; n < 1 || n > 10 {
		return unknown
	}
	if i+1 >= len(p) || p[i] != ':' || p[i+1] != ' ' {
		return unknown
	}
	return string(p[:i])
}

func isStdLogNameByte(c byte) bool {
	switch {
	case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9':
		return true
	case c == '_', c == '-', c == '.':
		return true
	}
	return false
}
