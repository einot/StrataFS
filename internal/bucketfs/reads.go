package bucketfs

// Whether the store answers the fetches of a mount, as a machine over one table, and the
// two lines that tell the operator.
//
// Spec: docs/adr/0069-the-new-backend-answers-each-call-from-one-view-and-a-read-waits-while-the-store-is-away.md §5; docs/vocabulary.md V20

import (
	"fmt"
	"log/slog"
	"sync"
	"time"

	"strata/internal/fsm"
	"strata/internal/point"
)

// warnTime is the least time from one Warn to the next. Clients repeat a waiting call for as
// long as the store is away, so a line for each would fill the log.
const warnTime = 5 * time.Minute

type readHealth uint32

const (
	readsAnswered readHealth = iota + 1 // the store answered the last fetch that counts, or none has failed yet
	readsAway                           // a fetch has failed, and the store has answered none since
)

type readEvent uint8

const (
	readsFetchFailed readEvent = iota + 1 // a fetch failed because the store is away, or a clock cut it
	readsFetchDone                        // the store answered a fetch, also with something lost
)

// The machine decides only what is logged. It opens and closes no gate, so its transitions
// are not security-relevant and ask no policy (ADR 0018 §5).
var readHealths = fsm.NewTable("reads",
	fsm.Edge[readHealth, readEvent]{From: readsAnswered, On: readsFetchFailed, To: readsAway},
	fsm.Edge[readHealth, readEvent]{From: readsAway, On: readsFetchFailed, To: readsAway},
	fsm.Edge[readHealth, readEvent]{From: readsAway, On: readsFetchDone, To: readsAnswered})

func (h readHealth) String() string {
	switch h {
	case readsAnswered:
		return "Answered"
	case readsAway:
		return "Away"
	}
	return fmt.Sprintf("readHealth(%d)", uint32(h))
}

func (e readEvent) String() string {
	switch e {
	case readsFetchFailed:
		return "FetchFailed"
	case readsFetchDone:
		return "FetchDone"
	}
	return fmt.Sprintf("readEvent(%d)", uint8(e))
}

// storeReads is what all fetchers of a mount share.
type storeReads struct {
	clock point.Clock
	log   *slog.Logger

	// reads is read without a lock, so that the usual fetch takes none. Every Fire on it is
	// made under mu, after a second look at the state.
	reads *fsm.Atomic[readHealth, readEvent]

	// mu guards the fields below. What to log is decided and logged in one hold of it. Else
	// the Warn of an outage could come after the Info that ends it. Only a fetch that fails,
	// and an answer while the store is away, take it. The handler of the log calls nothing of
	// this package, so it cannot wait for mu.
	mu       sync.Mutex
	failures int       // since the store went away
	since    time.Time // when it went away
	warns    int       // since it went away
	lastWarn time.Time // zero before the first one of the mount. It stays when the store comes back
}

func newStoreReads(clock point.Clock, log *slog.Logger) *storeReads {
	return &storeReads{clock: clock, log: log, reads: fsm.NewAtomic(readHealths, readsAnswered)}
}

// failed says that a fetch ended with err because the store is away.
func (s *storeReads) failed(err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	from, ok := s.fireLocked(readsFetchFailed)
	if !ok {
		return
	}
	now := s.clock.Now()
	if from == readsAnswered {
		s.failures, s.since, s.warns = 0, now, 0
	}
	s.failures++
	if !s.lastWarn.IsZero() && now.Sub(s.lastWarn) < warnTime {
		return
	}
	s.lastWarn = now
	s.warns++
	s.log.Warn("the store does not answer reads; programs that need it wait",
		"err", err.Error(), "failures", s.failures, "since", s.since)
}

// answered says that the store answered a fetch.
func (s *storeReads) answered() {
	if s.reads.State() == readsAnswered {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.reads.State() == readsAnswered {
		return // another answer was first
	}
	if _, ok := s.fireLocked(readsFetchDone); !ok || s.warns == 0 {
		return
	}
	s.log.Info("the store answers reads again",
		"failures", s.failures, "after", s.clock.Now().Sub(s.since))
}

// fireLocked fires one event in a hold of mu. The table has every edge that is fired here, so
// a refusal cannot happen. It would change no answer of a fetch, so it is only logged.
func (s *storeReads) fireLocked(on readEvent) (from readHealth, ok bool) {
	from, _, err := s.reads.Fire(on)
	if err != nil {
		s.log.Error("illegal transition", "machine", readHealths.Name(), "err", err)
		return from, false
	}
	return from, true
}
