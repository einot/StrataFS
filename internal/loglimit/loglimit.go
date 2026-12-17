// Package loglimit limits how often each log message is written. Each message
// has a bucket of Burst tokens that refills by one token each Interval; a
// record with no token is dropped, and the next record of that message that is
// written carries dropped=N, the number dropped since it was last written.
//
// Spec: docs/adr/0055-each-log-message-is-limited-to-a-burst-of-10-then-one-every-5-s.md §2, §3, §4, §5, §6
package loglimit

import (
	"context"
	"log/slog"
	"sync"
	"time"
)

const (
	Burst       = 10              // tokens in a full bucket
	Interval    = 5 * time.Second // the time for one token
	MaxMessages = 1024            // buckets before the overflow bucket
)

// Handler is a slog.Handler that puts the limit in front of next. Handlers
// derived by WithAttrs and WithGroup share its buckets.
type Handler struct {
	next  slog.Handler
	state *state
}

// state is shared by a Handler and every handler derived from it.
type state struct {
	now      func() time.Time
	mu       sync.Mutex
	buckets  map[string]*bucket
	overflow *bucket
}

type bucket struct {
	tokens  int
	refill  time.Time
	dropped int
}

// New returns a Handler that limits the records it passes to next. A nil now
// means time.Now.
func New(next slog.Handler, now func() time.Time) *Handler {
	if now == nil {
		now = time.Now
	}
	s := &state{now: now, buckets: make(map[string]*bucket)}
	return &Handler{next: next, state: s}
}

// Enabled is next's, so that a record below the level is never counted.
func (h *Handler) Enabled(ctx context.Context, level slog.Level) bool {
	return h.next.Enabled(ctx, level)
}

// Handle writes r through next if its message's bucket has a token, and drops
// it otherwise.
//
// Spec: docs/adr/0055-each-log-message-is-limited-to-a-burst-of-10-then-one-every-5-s.md §2, §3, §4
func (h *Handler) Handle(ctx context.Context, r slog.Record) error {
	n, ok := h.state.take(r.Message)
	if !ok {
		return nil
	}
	if n > 0 {
		// r shares its attribute storage with the caller's copy, so dropped
		// goes on a clone.
		r = r.Clone()
		r.AddAttrs(slog.Int("dropped", n))
	}
	return h.next.Handle(ctx, r)
}

// take spends a token of msg's bucket. It reports whether the record is
// written and, if it is, how many records were dropped before it.
func (s *state) take(msg string) (int, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()

	t := s.now()
	b := s.buckets[msg]
	if b == nil {
		if len(s.buckets) < MaxMessages {
			b = &bucket{tokens: Burst, refill: t}
			s.buckets[msg] = b
		} else {
			if s.overflow == nil {
				s.overflow = &bucket{tokens: Burst, refill: t}
			}
			b = s.overflow
		}
	}

	if b.tokens < Burst {
		if k := int(t.Sub(b.refill) / Interval); k > 0 {
			b.tokens = min(Burst, b.tokens+k)
			b.refill = b.refill.Add(time.Duration(k) * Interval)
		}
	}
	if b.tokens == Burst {
		b.refill = t
	}

	if b.tokens > 0 {
		b.tokens--
		n := b.dropped
		b.dropped = 0
		return n, true
	}
	b.dropped++
	return 0, false
}

// WithAttrs returns a Handler over next.WithAttrs(attrs) that shares h's
// buckets.
func (h *Handler) WithAttrs(attrs []slog.Attr) slog.Handler {
	return &Handler{next: h.next.WithAttrs(attrs), state: h.state}
}

// WithGroup returns a Handler over next.WithGroup(name) that shares h's
// buckets.
func (h *Handler) WithGroup(name string) slog.Handler {
	return &Handler{next: h.next.WithGroup(name), state: h.state}
}
