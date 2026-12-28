// Package sunrpc implements the ONC RPC v2 (RFC 5531) server framing that
// NFSv3 and the MOUNT protocol ride on: record marking over TCP, call and
// reply headers, and AUTH_SYS credentials.
package sunrpc

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"sync"
	"sync/atomic"
	"time"

	"strata/internal/fsm"
	"strata/internal/xdr"
)

// Message types and reply states from RFC 5531.
const (
	callMsg  = 0
	replyMsg = 1

	msgAccepted = 0
	msgDenied   = 1

	// accept_stat
	success      = 0
	progUnavail  = 1
	progMismatch = 2
	procUnavail  = 3
	garbageArgs  = 4
	systemErr    = 5

	// reject_stat
	rpcMismatch = 0
	authError   = 1

	authNone = 0
	authSys  = 1

	rpcVersion = 2
)

// maxRecord bounds a single RPC record (ADR 0057 §1). The largest NFS WRITE
// carries wtmax, 1 MiB, plus at most 928 bytes of headers, so one page above
// the payload holds it; that is knfsd's sv_max_mesg rule. Anything larger is
// a malformed or hostile client.
const maxRecord = 1<<20 + 4<<10 // 1052672 bytes

// The bounds RFC 5531 §8.2 and Appendix A set on a call's credential and
// verifier, and the auth_stat values that refuse a call past them
// (ADR 0044 §1).
const (
	maxAuthBody    = 400 // opaque_auth body, every flavor, credential and verifier
	maxMachineName = 255 // authsys_parms machinename
	maxGIDs        = 16  // authsys_parms gids

	authBadCred = 1 // AUTH_BADCRED
	authBadVerf = 3 // AUTH_BADVERF
)

// Cred carries the AUTH_SYS identity a client asserts. NFS auth is advisory by
// design: the client states who it is and the server believes it, and RFC 5531
// Appendix A warns that this flavor "does not guarantee any security for the
// users or providers of a service, in itself". By default the server binds
// loopback (--listen defaults to 127.0.0.1:20490), which keeps other machines
// out but not other local users: any local process can connect and claim any
// uid. A --listen address off loopback drops even that, exposing the server to
// every host that can reach the port. A Cred is the claim as sent, uid and gid
// 0 included; internal/nfs squashes those when it makes a vfs.Caller of it
// (README.md, "Honest limitations"; ADR 0015, ADR 0043). GIDs holds at most 16
// groups and Machine at most 255 bytes, since a call past either is refused
// (ADR 0044 §1).
type Cred struct {
	UID, GID uint32
	GIDs     []uint32
	Machine  string
}

// Handler serves one procedure of one program version. It decodes arguments
// from args and writes its reply body into res. Returning ErrGarbageArgs makes
// the server reply GARBAGE_ARGS; any other error becomes SYSTEM_ERR.
type Handler interface {
	Call(ctx context.Context, proc uint32, cred Cred, args *xdr.Reader, res *xdr.Writer) error
	// HasProc reports whether a procedure number exists, so the server can
	// answer PROC_UNAVAIL rather than mis-decoding.
	HasProc(proc uint32) bool

	// Idempotent reports whether executing proc more than once is equivalent
	// to executing it once. The server caches and replays replies for
	// procedures where this is false, so that a retransmission does not
	// re-execute the operation. Implementations should answer false for any
	// procedure they are unsure of: a needless cache entry is cheap, a
	// wrongly re-executed operation is not.
	Idempotent(proc uint32) bool
}

var ErrGarbageArgs = errors.New("sunrpc: garbage arguments")

type progKey struct {
	prog, vers uint32
}

// Server dispatches RPC calls to registered programs over TCP.
type Server struct {
	mu       sync.RWMutex
	programs map[progKey]Handler
	versions map[uint32][]uint32 // prog -> supported versions, for PROG_MISMATCH
	log      *slog.Logger

	// maxInFlight bounds concurrent request goroutines per connection so a
	// client cannot make the server spawn without limit.
	maxInFlight int
	// maxPermits bounds the calls of one connection that may wait long. It is
	// below maxInFlight, so that some places always turn over (ADR 0068 §8).
	maxPermits int
	// maxBulkPermits bounds those of them that are bulk calls.
	maxBulkPermits int

	// maxConns bounds the connections registered at once (ADR 0056 §2).
	maxConns int
	// idleTimeout closes a connection with no activity and no call outstanding, and bounds the time a record may take to arrive (ADR 0056 §4).
	idleTimeout time.Duration
	// writeTimeout bounds the write of one reply record (ADR 0058 §1).
	writeTimeout time.Duration
	// clockBase anchors each connection's last activity, kept as nanoseconds
	// since it, so the times compared are monotonic and immune to a wall-clock
	// step.
	clockBase time.Time

	// cache replays replies to retransmitted non-idempotent calls. connSerial
	// names each accepted connection for its keys; it starts at zero and is
	// incremented before use, so no connection is ever 0 and none is reused.
	cache      *replyCache
	connSerial atomic.Uint64

	// lifeMu guards serverState, conns and drained: every State and Fire of
	// serverState is made holding it. It is never held together with a
	// connection's writeMu (ADR 0033 §4).
	lifeMu sync.Mutex
	// serverState is the server's lifecycle. Both its edges only narrow and
	// no caller causes either, so neither asks a policy (ADR 0033 §7).
	serverState *fsm.Machine[serverPhase, serverEvent]
	// conns is every connection registered and not yet unregistered.
	conns map[*rpcConn]struct{}
	// drained is closed when the last connection unregisters during a
	// Shutdown's drain, and nil otherwise.
	drained chan struct{}

	// callCtx is the context that the context of every handler's Call is made
	// from. Only Shutdown, at serverHalt, cancels it, so that no call a
	// cancelled context fails is answered with that failure (ADR 0033 §2, §4).
	callCtx     context.Context
	cancelCalls context.CancelFunc
}

func NewServer(log *slog.Logger) *Server {
	callCtx, cancelCalls := context.WithCancel(context.Background())
	return &Server{
		programs:       make(map[progKey]Handler),
		versions:       make(map[uint32][]uint32),
		log:            log,
		maxInFlight:    64,
		maxPermits:     48,
		maxBulkPermits: 32,
		maxConns:       64,
		idleTimeout:    6 * time.Minute,
		writeTimeout:   30 * time.Second,
		clockBase:      time.Now(),
		cache:          newReplyCache(replyCacheMaxEntries, replyCacheMaxAge),
		serverState:    fsm.NewMachine(serverPhases, serverServing),
		conns:          make(map[*rpcConn]struct{}),
		callCtx:        callCtx,
		cancelCalls:    cancelCalls,
	}
}

// ErrShutdown is Shutdown's answer once shutdown has begun.
var ErrShutdown = errors.New("sunrpc: server is already shutting down")

func (s *Server) Register(prog, vers uint32, h Handler) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.programs[progKey{prog, vers}] = h
	s.versions[prog] = append(s.versions[prog], vers)
}

// Serve accepts connections until ctx is done or Accept fails with an error
// that is not temporary, which it returns. A temporary error, such as running
// out of file descriptors, is retried after the next wait in acceptDelay's
// schedule, and a successful Accept resets the schedule. Serve returns nil
// exactly when ctx is done (ADR 0016 §1).
func (s *Server) Serve(ctx context.Context, ln net.Listener) error {
	go func() {
		<-ctx.Done()
		ln.Close()
	}()
	var wait time.Duration
	for {
		conn, err := ln.Accept()
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			var ne net.Error
			if errors.As(err, &ne) && ne.Temporary() {
				wait = acceptDelay(wait)
				s.log.Warn("accept failed, retrying", "err", err, "delay", wait)
				t := time.NewTimer(wait)
				select {
				case <-ctx.Done():
					t.Stop()
					return nil
				case <-t.C:
				}
				continue
			}
			return err
		}
		wait = 0
		go s.serveConn(conn)
	}
}

// acceptDelay returns the wait before retrying a temporary Accept error, given
// the previous wait, or 0 if the last Accept succeeded. It starts at 5 ms and
// doubles up to 1 s, the schedule net/http's Server.Serve uses, so a server out
// of file descriptors neither spins nor stops serving (ADR 0016 §1).
func acceptDelay(prev time.Duration) time.Duration {
	const (
		first = 5 * time.Millisecond
		limit = 1 * time.Second
	)
	if prev <= 0 {
		return first
	}
	if prev >= limit/2 {
		return limit
	}
	if d := 2 * prev; d > first {
		return d
	}
	return first
}

// Shutdown stops the server admitting records and waits for the calls it
// admitted, until every connection has closed or ctx is done.
//
// It fires serverStopDispatch, in the same hold of lifeMu that admit reads
// the state in, so every record is admitted before it or refused after it,
// and sets every registered connection's read deadline to now, which ends a
// blocked read without losing the replies still to come. Each connection then
// answers what it admitted, closes and unregisters. If ctx is done first,
// each connection still registered is closed, its socket first, so that a
// reply write blocked on it returns, and then its machine, in the hold of its
// writeMu, so that no reply is written to it afterwards. Only then does it
// fire serverHalt and cancel the calls' context, so that no call that
// context fails is answered with that failure.
//
// It returns nil if every connection closed in time, ctx.Err() otherwise, and
// an error matching ErrShutdown, having changed nothing, once shutdown has
// begun. A handler still running when it returns keeps running under a
// cancelled context, and its reply is dropped.
//
// Spec: docs/adr/0033-a-clean-shutdown-answers-no-call-after-its-final-commit.md §2, §4
//
// TLA+: docs/tla/NfsDurability.tla StopDispatch, StopRead, DrainCalls, DrainTimeout, Hangup
func (s *Server) Shutdown(ctx context.Context) error {
	s.lifeMu.Lock()
	if st := s.serverState.State(); st != serverServing {
		s.lifeMu.Unlock()
		return ErrShutdown
	}
	if from, _, err := s.serverState.Fire(serverStopDispatch); err != nil {
		s.lifeMu.Unlock()
		s.logIllegal(serverPhases.Name(), from, serverStopDispatch, err)
		return err
	}
	conns := make([]*rpcConn, 0, len(s.conns))
	for c := range s.conns {
		conns = append(conns, c)
	}
	// No connection registers once the server is Draining, so the set only
	// shrinks, and the serveConn that empties it closes drained.
	drained := make(chan struct{})
	if len(s.conns) == 0 {
		close(drained)
	} else {
		s.drained = drained
	}
	s.lifeMu.Unlock()

	for _, c := range conns {
		// A connection that has already closed its socket answers an error,
		// and has nothing left to stop.
		c.conn.SetReadDeadline(time.Now())
	}

	var fireErrs []error
	ok := false
	select {
	case <-drained:
		ok = true
	case <-ctx.Done():
		// Both can be ready at once; a drain that finished is not cut.
		select {
		case <-drained:
			ok = true
		default:
		}
	}
	if !ok {
		s.lifeMu.Lock()
		left := make([]*rpcConn, 0, len(s.conns))
		for c := range s.conns {
			left = append(left, c)
		}
		s.lifeMu.Unlock()
		for _, c := range left {
			c.conn.Close()
			c.writeMu.Lock()
			if st := c.connState.State(); st != connClosed {
				if from, _, err := c.connState.Fire(connHangup); err != nil {
					s.logIllegal(connPhases.Name(), from, connHangup, err)
					fireErrs = append(fireErrs, err)
				}
			}
			c.writeMu.Unlock()
		}
		s.log.Warn("shutdown closed the connections still open at its bound", "connections", len(left))
	}

	s.lifeMu.Lock()
	from, _, err := s.serverState.Fire(serverHalt)
	s.lifeMu.Unlock()
	if err != nil {
		s.logIllegal(serverPhases.Name(), from, serverHalt, err)
		fireErrs = append(fireErrs, err)
	}
	s.cancelCalls()

	var result error
	if !ok {
		result = ctx.Err()
	}
	if len(fireErrs) == 0 {
		return result
	}
	return errors.Join(append([]error{result}, fireErrs...)...)
}

// logIllegal records a Fire its table refused, with ADR 0014 §9's keys.
func (s *Server) logIllegal(machine string, from, on fmt.Stringer, err error) {
	s.log.Error(machine+": illegal transition",
		"machine", machine, "from", from.String(), "event", on.String(), "err", err)
}

// rpcConn is one connection serveConn serves.
type rpcConn struct {
	conn net.Conn
	// writeMu serialises reply writes, and guards connState: every State and
	// Fire of it is made holding writeMu, so that no reply is written once
	// the connection is Closed. It is never held together with lifeMu.
	writeMu sync.Mutex
	// connState is not security-relevant: it decides whether the server
	// writes, not whether a caller may do something (ADR 0033 §7).
	connState *fsm.Machine[connPhase, connEvent]
	// calls counts the calls admit admitted on this connection whose reply
	// is not yet written or dropped.
	calls sync.WaitGroup
	// pending is the same count, readable without waiting. It rises only in
	// admit, under lifeMu, so a zero read in a hold of lifeMu stays zero for
	// the rest of that hold (ADR 0056 §3).
	pending atomic.Int64
	// lastActive is the connection's last activity, in nanoseconds since the
	// server's clockBase: its registration, the last record read whole, or
	// the last reply written whole (ADR 0056 §3, §4).
	lastActive atomic.Int64
}

// touch records activity on c now.
func (s *Server) touch(c *rpcConn) {
	c.lastActive.Store(int64(time.Since(s.clockBase)))
}

// lastActivity returns the time of c's last activity, with a monotonic reading.
func (s *Server) lastActivity(c *rpcConn) time.Time {
	return s.clockBase.Add(time.Duration(c.lastActive.Load()))
}

// pickVictim returns the registered connection with no call outstanding and
// the earliest last activity, or nil if every one has a call outstanding. The
// caller holds lifeMu. The choice of victim is part of the connection-limit
// gate E16 exempts from the policy rule (ADR 0056 §8).
//
// Spec: docs/adr/0056-at-most-64-connections-and-an-idle-one-is-closed-after-6-minutes.md §2, §3, §8
func (s *Server) pickVictim() *rpcConn {
	var victim *rpcConn
	var oldest int64
	for c := range s.conns {
		if c.pending.Load() != 0 {
			continue
		}
		if t := c.lastActive.Load(); victim == nil || t < oldest {
			victim, oldest = c, t
		}
	}
	return victim
}

// armReadDeadline sets c's read deadline idleTimeout from now, and reports
// true, exactly when the server is Serving and c is registered. Making the
// call only in that hold of lifeMu is what keeps it from overwriting the
// deadline Shutdown sets after its StopDispatch (ADR 0056 §4).
func (s *Server) armReadDeadline(c *rpcConn) bool {
	s.lifeMu.Lock()
	defer s.lifeMu.Unlock()
	if !s.servingLocked(c) {
		return false
	}
	c.conn.SetReadDeadline(time.Now().Add(s.idleTimeout))
	return true
}

// servingLocked reports whether the server is Serving and c is registered.
// The caller holds lifeMu.
func (s *Server) servingLocked(c *rpcConn) bool {
	if s.serverState.State() != serverServing {
		return false
	}
	_, ok := s.conns[c]
	return ok
}

// idleVerdict is what a read deadline that passed with no byte read means.
type idleVerdict int

const (
	idleEnd       idleVerdict = iota // stop reading, and log nothing
	idleReadAgain                    // the deadline is moved; read again
	idleClose                        // the connection is idle; close it
)

// afterIdleDeadline decides what a read deadline that passed before any byte
// of a record arrived means, and moves the deadline when c is to keep
// reading. For idleClose it also returns how long c has been idle.
//
// Spec: docs/adr/0056-at-most-64-connections-and-an-idle-one-is-closed-after-6-minutes.md §4, §6
func (s *Server) afterIdleDeadline(c *rpcConn) (idleVerdict, time.Duration) {
	s.lifeMu.Lock()
	defer s.lifeMu.Unlock()
	if !s.servingLocked(c) {
		return idleEnd, 0
	}
	now := time.Now()
	if c.pending.Load() > 0 {
		c.conn.SetReadDeadline(now.Add(s.idleTimeout))
		return idleReadAgain, 0
	}
	last := s.lastActivity(c)
	if expiry := last.Add(s.idleTimeout); expiry.After(now) {
		c.conn.SetReadDeadline(expiry)
		return idleReadAgain, 0
	}
	return idleClose, now.Sub(last)
}

// admit reports whether a record read on c may be executed: exactly when the
// server is Serving and c is still registered. In the same hold of lifeMu it
// counts the call in c's WaitGroup and in its pending count, so every
// admitted call is counted before the drain can look, and a connection with a
// call is never chosen as the connection limit's victim. It judges the
// server's lifecycle, not the caller, and is the gate E14 exempts from the
// policy rule (ADR 0033 §7). Its refusal of a connection that is no longer
// registered, because the connection limit closed it, is part of the gate E16
// exempts (ADR 0056 §8).
//
// Spec: docs/adr/0033-a-clean-shutdown-answers-no-call-after-its-final-commit.md §4, §7; docs/adr/0056-at-most-64-connections-and-an-idle-one-is-closed-after-6-minutes.md §5, §8
//
// TLA+: docs/tla/NfsDurability.tla Admit, Refuse
func (s *Server) admit(c *rpcConn) bool {
	s.lifeMu.Lock()
	defer s.lifeMu.Unlock()
	if !s.servingLocked(c) {
		return false
	}
	c.calls.Add(1)
	c.pending.Add(1)
	return true
}

// serveConn serves one connection. It registers it only while the server is
// Serving, and otherwise closes it unread: that refusal is part of the gate
// E14 exempts (ADR 0033 §7). With maxConns connections registered it closes
// the one with no call outstanding that has been idle longest to make room,
// or, if every one has a call outstanding, closes the new connection unread.
// The connection limit, its choice of victim and its refusal are the gate E16
// exempts from the policy rule (ADR 0056 §8).
//
// It reads records until end of file, an error, the read deadline Shutdown
// sets, an oversized record or a record admit refuses, which is dropped
// unexecuted and unanswered. It also stops when idleTimeout passes with no
// activity and no call outstanding, or when a record takes longer than
// idleTimeout to arrive whole. Then it stops reading, waits for every call it
// admitted, closes the connection unless Shutdown already has, and
// unregisters it. A call whose goroutine starts only after the calls' context
// is cancelled skips its handler and writes no reply, so that no handler is
// called after Shutdown returns (ADR 0033 §4). A reply not written within
// writeTimeout closes the socket, and the connection then ends as usual.
//
// Spec: docs/adr/0033-a-clean-shutdown-answers-no-call-after-its-final-commit.md §1, §4; docs/adr/0056-at-most-64-connections-and-an-idle-one-is-closed-after-6-minutes.md §2, §3, §4, §6; docs/adr/0058-a-reply-not-written-within-30-s-closes-its-connection.md §1, §2, §3, §4
//
// TLA+: docs/tla/NfsDurability.tla Admit, Refuse, StopRead, Reply, Hangup, DrainCalls
func (s *Server) serveConn(conn net.Conn) {
	c := &rpcConn{conn: conn, connState: fsm.NewMachine(connPhases, connOpen)}

	s.lifeMu.Lock()
	if s.serverState.State() != serverServing {
		s.lifeMu.Unlock()
		conn.Close()
		return
	}
	var victim *rpcConn
	var victimIdle time.Duration
	if len(s.conns) >= s.maxConns {
		victim = s.pickVictim()
		if victim == nil {
			s.lifeMu.Unlock()
			conn.Close()
			s.log.Warn("connection limit reached, refused a connection",
				"peer", conn.RemoteAddr(), "limit", s.maxConns)
			return
		}
		victimIdle = time.Since(s.lastActivity(victim))
		// Unregistered, the victim's read loop stops at its next look and
		// admit refuses whatever it has read, so it ends by the usual path.
		delete(s.conns, victim)
	}
	s.touch(c)
	s.conns[c] = struct{}{}
	s.lifeMu.Unlock()

	if victim != nil {
		victim.conn.Close()
		s.log.Warn("connection limit reached, closed the longest idle connection",
			"peer", victim.conn.RemoteAddr(), "idle", victimIdle, "limit", s.maxConns)
	}

	connID := s.connSerial.Add(1)
	if tc, ok := conn.(*net.TCPConn); ok {
		tc.SetNoDelay(true)
	}

	sem := make(chan struct{}, s.maxInFlight)
	permits := newConnPermits(s.maxPermits, s.maxBulkPermits)
read:
	for {
		if !s.armReadDeadline(c) {
			break
		}
		var rec []byte
		// Reading again after an idle deadline does not come back through
		// armReadDeadline, which would push a deadline set from the last
		// activity later.
		for {
			r, started, err := readRecord(conn)
			if err == nil {
				rec = r
				break
			}
			if !errors.Is(err, os.ErrDeadlineExceeded) {
				if err != io.EOF {
					s.log.Debug("connection closed", "peer", conn.RemoteAddr(), "err", err)
				}
				break read
			}
			// A record begun and not finished within idleTimeout is cut off.
			if started {
				break read
			}
			verdict, idle := s.afterIdleDeadline(c)
			switch verdict {
			case idleReadAgain:
				continue
			case idleClose:
				s.log.Debug("idle connection closed", "peer", conn.RemoteAddr(), "idle", idle)
			}
			break read
		}
		s.touch(c)

		// Waiting for a slot ends at the drain's end, when no call admitted
		// afterwards could be answered anyway.
		select {
		case sem <- struct{}{}:
		case <-s.callCtx.Done():
			break read
		}
		if !s.admit(c) {
			<-sem
			break
		}
		// Requests are served concurrently: NFS clients pipeline several calls
		// over one connection and match replies by xid, so ordering is not
		// required and a slow call must not stall the rest.
		go func(rec []byte) {
			// Deferred calls run last first: after the reply's write and its
			// activity stamp the call's permit is given back, then the slot is
			// freed, then the pending count falls, and only then is the call
			// done for the drain.
			defer c.calls.Done()
			defer c.pending.Add(-1)
			defer func() { <-sem }()
			call := permits.newCall()
			defer call.end()
			// A call admitted before StopDispatch whose goroutine first runs
			// after the drain's end calls no handler: after Shutdown returns,
			// none is called (ADR 0033 §4).
			if s.callCtx.Err() != nil {
				return
			}
			ctx := context.WithValue(s.callCtx, permitKey{}, call)
			reply := s.dispatch(ctx, connID, rec)
			if reply == nil {
				return
			}
			c.writeMu.Lock()
			defer c.writeMu.Unlock()
			if c.connState.State() == connClosed {
				return
			}
			// The deadline is set afresh for each reply and never cleared:
			// the next reply's write sets its own (ADR 0058 §1).
			conn.SetWriteDeadline(time.Now().Add(s.writeTimeout))
			if err := writeRecord(conn, reply); err != nil {
				// The read loop's end fires the Hangup, so a failed write
				// only closes the socket.
				if errors.Is(err, os.ErrDeadlineExceeded) {
					conn.Close()
					s.log.Warn("reply not written in time, closed the connection",
						"peer", conn.RemoteAddr(), "timeout", s.writeTimeout)
					return
				}
				s.log.Debug("write failed", "peer", conn.RemoteAddr(), "err", err)
				conn.Close()
				return
			}
			s.touch(c)
		}(rec)
	}

	c.writeMu.Lock()
	if c.connState.State() == connOpen {
		if from, _, err := c.connState.Fire(connStopRead); err != nil {
			s.logIllegal(connPhases.Name(), from, connStopRead, err)
		}
	}
	c.writeMu.Unlock()

	c.calls.Wait()

	c.writeMu.Lock()
	if c.connState.State() != connClosed {
		conn.Close()
		if from, _, err := c.connState.Fire(connHangup); err != nil {
			s.logIllegal(connPhases.Name(), from, connHangup, err)
		}
	}
	c.writeMu.Unlock()

	s.lifeMu.Lock()
	delete(s.conns, c)
	if s.drained != nil && len(s.conns) == 0 {
		close(s.drained)
		s.drained = nil
	}
	s.lifeMu.Unlock()
}

// dispatch decodes one call and produces the complete reply record, or nil if
// the message is not a call we should answer at all. connID is the serial of
// the connection rec arrived on, and scopes the duplicate request cache to it.
//
// The result is named so that the deferred cache resolution below sees
// whatever each return statement hands back, without every exit path having
// to remember to record it.
func (s *Server) dispatch(ctx context.Context, connID uint64, rec []byte) (reply []byte) {
	r := xdr.NewReader(rec)
	xid := r.Uint32()
	mtype := r.Uint32()
	if r.Err() != nil || mtype != callMsg {
		return nil
	}

	rpcvers := r.Uint32()
	prog := r.Uint32()
	vers := r.Uint32()
	proc := r.Uint32()
	if r.Err() != nil {
		return nil
	}
	if rpcvers != rpcVersion {
		return rejectMismatch(xid, rpcVersion, rpcVersion)
	}

	cred, err := readCred(r)
	if err != nil {
		return rejectAuth(xid, authBadCred)
	}
	// Verifier: any within the bound is accepted, and its contents are not
	// checked. AUTH_SYS has no real verifier, and we do not support
	// RPCSEC_GSS.
	if _, _, err := readOpaqueAuth(r); err != nil {
		return rejectAuth(xid, authBadVerf)
	}

	s.mu.RLock()
	h, ok := s.programs[progKey{prog, vers}]
	known := s.versions[prog]
	s.mu.RUnlock()

	if !ok {
		if len(known) > 0 {
			lo, hi := known[0], known[0]
			for _, v := range known {
				if v < lo {
					lo = v
				}
				if v > hi {
					hi = v
				}
			}
			return acceptedErr(xid, progMismatch, func(w *xdr.Writer) {
				w.Uint32(lo)
				w.Uint32(hi)
			})
		}
		return acceptedErr(xid, progUnavail, nil)
	}
	if !h.HasProc(proc) {
		return acceptedErr(xid, procUnavail, nil)
	}

	// Everything above is a pure function of the call header and is never
	// cached. From here on a non-idempotent call's reply is cached whatever
	// its status, so a retransmission gets the original's bytes.
	if !h.Idempotent(proc) {
		k := replyKey{conn: connID, xid: xid, prog: prog, vers: vers, proc: proc}
		prior, state := s.cache.begin(k)
		switch state {
		case cacheHit:
			return prior
		case cacheInFlight:
			// The original is still executing; its reply will answer the
			// client, and the client's own retransmission covers a loss.
			return nil
		}
		// Runs on every way out, including a panic in the encoding below that
		// nothing recovers, so a key is never left in flight by a call that
		// has stopped executing.
		defer func() {
			if len(reply) == 0 {
				s.cache.abandon(k)
			} else {
				s.cache.finish(k, reply)
			}
		}()
	}

	body := xdr.NewWriter()
	callErr := func() (err error) {
		// A panic in a procedure must not take down the whole server; turn it
		// into SYSTEM_ERR for this one call.
		defer func() {
			if p := recover(); p != nil {
				s.log.Error("panic in RPC handler", "prog", prog, "proc", proc, "panic", p)
				err = fmt.Errorf("panic: %v", p)
			}
		}()
		return h.Call(ctx, proc, cred, r, body)
	}()

	switch {
	case errors.Is(callErr, ErrGarbageArgs):
		return acceptedErr(xid, garbageArgs, nil)
	case callErr != nil:
		s.log.Error("rpc handler failed", "prog", prog, "proc", proc, "err", callErr)
		return acceptedErr(xid, systemErr, nil)
	}

	w := xdr.NewWriter()
	replyHeader(w, xid, success)
	w.Fixed(body.Bytes())
	return w.Bytes()
}

func replyHeader(w *xdr.Writer, xid uint32, stat uint32) {
	w.Uint32(xid)
	w.Uint32(replyMsg)
	w.Uint32(msgAccepted)
	// Verifier returned to the client: always AUTH_NONE with an empty body.
	w.Uint32(authNone)
	w.Uint32(0)
	w.Uint32(stat)
}

func acceptedErr(xid, stat uint32, extra func(*xdr.Writer)) []byte {
	w := xdr.NewWriter()
	replyHeader(w, xid, stat)
	if extra != nil {
		extra(w)
	}
	return w.Bytes()
}

func rejectAuth(xid, stat uint32) []byte {
	w := xdr.NewWriter()
	w.Uint32(xid)
	w.Uint32(replyMsg)
	w.Uint32(msgDenied)
	w.Uint32(authError)
	w.Uint32(stat)
	return w.Bytes()
}

func rejectMismatch(xid, lo, hi uint32) []byte {
	w := xdr.NewWriter()
	w.Uint32(xid)
	w.Uint32(replyMsg)
	w.Uint32(msgDenied)
	w.Uint32(rpcMismatch)
	w.Uint32(lo)
	w.Uint32(hi)
	return w.Bytes()
}

// readOpaqueAuth reads a credential or a verifier. It checks the body's length
// before copying it, so a body past the bound costs no allocation
// (ADR 0044 §1).
func readOpaqueAuth(r *xdr.Reader) (flavor uint32, body []byte, err error) {
	flavor = r.Uint32()
	n := r.Uint32()
	if r.Err() != nil {
		return 0, nil, r.Err()
	}
	if err := xdr.CheckLen(n, maxAuthBody); err != nil {
		return 0, nil, err
	}
	body = r.Fixed(int(n))
	return flavor, body, r.Err()
}

func readCred(r *xdr.Reader) (Cred, error) {
	flavor, body, err := readOpaqueAuth(r)
	if err != nil {
		return Cred{}, err
	}
	if flavor != authSys {
		// AUTH_NONE and anything else map to nobody; the mount is still usable
		// for world-readable paths.
		return Cred{UID: 65534, GID: 65534}, nil
	}
	br := xdr.NewReader(body)
	br.Uint32() // stamp
	machine := br.String()
	uid := br.Uint32()
	gid := br.Uint32()
	n := br.Uint32()
	if br.Err() != nil {
		return Cred{}, br.Err()
	}
	if len(machine) > maxMachineName {
		return Cred{}, xdr.ErrTooLong
	}
	if err := xdr.CheckLen(n, maxGIDs); err != nil {
		return Cred{}, err
	}
	gids := make([]uint32, 0, n)
	for i := uint32(0); i < n; i++ {
		gids = append(gids, br.Uint32())
	}
	if br.Err() != nil {
		return Cred{}, br.Err()
	}
	return Cred{UID: uid, GID: gid, GIDs: gids, Machine: machine}, nil
}

// readRecord reads one complete RPC record, reassembling continuation
// fragments. On an error, started reports whether any byte of the record had
// been read, a partial header included, so that the caller can tell a quiet
// connection from a record that is slow to arrive (ADR 0056 §4).
//
// A header's length is only a claim, so the buffer grows with the bytes that
// actually arrive, never ahead of them by more than a doubling or 64 KiB, and
// never past what the headers claim. A client that sends headers and then
// stalls therefore pins little memory however much it claims.
//
// Spec: docs/adr/0057-an-rpc-record-is-at-most-1-mib-and-4-kib-and-its-memory-grows-as-it-arrives.md §1, §2, §3
func readRecord(r io.Reader) (rec []byte, started bool, err error) {
	const minGrow = 64 << 10
	var buf []byte
	var hdr [4]byte
	claimed := 0
	for {
		got, err := io.ReadFull(r, hdr[:])
		if got > 0 {
			started = true
		}
		if err != nil {
			return nil, started, err
		}
		h := binary.BigEndian.Uint32(hdr[:])
		last := h&0x80000000 != 0
		n := int(h & 0x7fffffff)
		if n > maxRecord-claimed {
			return nil, true, fmt.Errorf("sunrpc: record exceeds %d bytes", maxRecord)
		}
		claimed += n
		for len(buf) < claimed {
			if len(buf) == cap(buf) {
				// Explicit capacities rather than append, whose growth
				// could overshoot what the headers claim.
				newCap := max(minGrow, 2*len(buf))
				newCap = min(newCap, claimed)
				grown := make([]byte, len(buf), newCap)
				copy(grown, buf)
				buf = grown
			}
			// Read no further than this fragment's end, so the next
			// header is never taken as data.
			end := min(cap(buf), claimed)
			if _, err := io.ReadFull(r, buf[len(buf):end]); err != nil {
				return nil, true, err
			}
			buf = buf[:end]
		}
		if last {
			return buf, true, nil
		}
	}
}

// writeRecord writes a reply as a single final fragment.
func writeRecord(w io.Writer, body []byte) error {
	var hdr [4]byte
	binary.BigEndian.PutUint32(hdr[:], uint32(len(body))|0x80000000)
	if _, err := w.Write(append(hdr[:], body...)); err != nil {
		return err
	}
	return nil
}
