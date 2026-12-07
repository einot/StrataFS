package nfs

// Clean-room test for ADR 0033, "A clean shutdown answers no call after its
// final commit"
// (docs/adr/0033-a-clean-shutdown-answers-no-call-after-its-final-commit.md),
// the end-to-end block of §10, E1, which is #82's fourth done-when, written
// from §1 to §5 and §10 without reading the implementation.
//
// Covered:
//   - E1: TestShutdownAnswersNoCallAfterTheFinalCommit.
//
// It samples NfsDurability's AnsweredAfterFinal and LateDispatch against the
// code at 37be4f6: a CREATE sent after shutdown began must be neither
// executed nor answered, so the final commit holds every change that was
// answered.
//
// The wire constants of CREATE are spelled out here from RFC 1813 rather
// than taken from the implementation: CREATE is procedure 8 (§3.3.8),
// createmode3 GUARDED is 1, and time_how DONT_CHANGE is 0 (§2.5). The RPC
// envelope helper testReplyStatus is integration_test.go's.
//
// Safety (§10): every wait is bounded at e1Bound, 5 s, or less; the server,
// every connection, context and the held handler are released in t.Cleanup;
// nothing here is parallel.

import (
	"context"
	"encoding/binary"
	"errors"
	"io"
	"log/slog"
	"net"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"strata/internal/blobfs"
	"strata/internal/store"
	"strata/internal/sunrpc"
	"strata/internal/vfs"
	"strata/internal/xdr"
)

const (
	e1Bound         = 5 * time.Second
	e1ProcCreate    = uint32(8) // RFC 1813 §3.3.8
	e1CreateGuarded = uint32(1) // RFC 1813 createmode3 GUARDED
	e1DontChange    = uint32(0) // RFC 1813 §2.5 time_how DONT_CHANGE
)

// e1Handler is a sunrpc.Handler that delegates to nfs's program, counts its
// Calls, and holds the first CREATE until the test releases it.
type e1Handler struct {
	inner   sunrpc.Handler
	calls   atomic.Int32
	held    atomic.Bool
	entered chan struct{}
	release chan struct{}
	once    sync.Once
}

var _ sunrpc.Handler = (*e1Handler)(nil)

func (h *e1Handler) HasProc(proc uint32) bool { return h.inner.HasProc(proc) }

func (h *e1Handler) Idempotent(proc uint32) bool { return h.inner.Idempotent(proc) }

func (h *e1Handler) Call(ctx context.Context, proc uint32, cred sunrpc.Cred, args *xdr.Reader, res *xdr.Writer) error {
	h.calls.Add(1)
	if proc == e1ProcCreate && h.held.CompareAndSwap(false, true) {
		close(h.entered)
		<-h.release
	}
	return h.inner.Call(ctx, proc, cred, args, res)
}

// open releases the held CREATE. It may be called more than once.
func (h *e1Handler) open() {
	h.once.Do(func() { close(h.release) })
}

// e1CreateRecord is one complete CREATE call record, with AUTH_SYS
// credentials for 501:20, of name in dir, GUARDED, setting mode 0644.
func e1CreateRecord(xid uint32, dir []byte, name string) []byte {
	w := xdr.NewWriter()
	w.Uint32(xid)
	w.Uint32(0) // CALL
	w.Uint32(2) // RPC version
	w.Uint32(ProgramNFS)
	w.Uint32(VersionNFS)
	w.Uint32(e1ProcCreate)

	cred := xdr.NewWriter()
	cred.Uint32(0) // stamp
	cred.String("e1-client")
	cred.Uint32(501)
	cred.Uint32(20)
	cred.Uint32(1)
	cred.Uint32(20)
	w.Uint32(1) // AUTH_SYS
	w.Opaque(cred.Bytes())
	w.Uint32(0) // verifier flavor AUTH_NONE
	w.Uint32(0) // verifier length

	w.Opaque(dir)
	w.String(name)
	w.Uint32(e1CreateGuarded)
	w.Bool(true) // set mode
	w.Uint32(0o644)
	w.Bool(false) // uid
	w.Bool(false) // gid
	w.Bool(false) // size
	w.Uint32(e1DontChange)
	w.Uint32(e1DontChange)

	body := w.Bytes()
	rec := make([]byte, 4+len(body))
	binary.BigEndian.PutUint32(rec[:4], uint32(len(body))|0x80000000)
	copy(rec[4:], body)
	return rec
}

// e1Send writes rec on conn.
func e1Send(t *testing.T, conn net.Conn, rec []byte, what string) {
	t.Helper()
	if err := conn.SetWriteDeadline(time.Now().Add(e1Bound)); err != nil {
		t.Fatalf("%s: setting a write deadline: %v", what, err)
	}
	if _, err := conn.Write(rec); err != nil {
		t.Fatalf("%s: writing the call record: %v", what, err)
	}
}

// e1ReadRecord reads one complete reply record from conn within the given
// time.
func e1ReadRecord(conn net.Conn, within time.Duration) ([]byte, error) {
	if err := conn.SetReadDeadline(time.Now().Add(within)); err != nil {
		return nil, err
	}
	var out []byte
	for {
		var hdr [4]byte
		if _, err := io.ReadFull(conn, hdr[:]); err != nil {
			return nil, err
		}
		h := binary.BigEndian.Uint32(hdr[:])
		frag := make([]byte, int(h&0x7fffffff))
		if _, err := io.ReadFull(conn, frag); err != nil {
			return nil, err
		}
		out = append(out, frag...)
		if h&0x80000000 != 0 {
			return out, nil
		}
	}
}

// e1ReadUntilClosed reads complete reply records from conn with e1ReadRecord
// until a read fails, within one deadline of within from now, as
// internal/sunrpc's sdReadUntilClosed does. End of file, a partial record and
// then an error, and a reset all count as closed, and are returned as end; a
// read that only reaches the deadline fails the test. It reads at most
// e1MaxRecords records, so it cannot spin.
func e1ReadUntilClosed(t *testing.T, conn net.Conn, within time.Duration, what string) (records [][]byte, end error) {
	t.Helper()
	deadline := time.Now().Add(within)
	for len(records) < e1MaxRecords {
		left := time.Until(deadline)
		if left <= 0 {
			t.Errorf("%s: still open after %v with %d complete record(s) read, want it closed", what, within,
				len(records))
			return records, nil
		}
		rec, err := e1ReadRecord(conn, left)
		if err != nil {
			var nerr net.Error
			if errors.As(err, &nerr) && nerr.Timeout() {
				t.Errorf("%s: still open after %v (read: %v), want end of file or an error other than the read's "+
					"deadline", what, within, err)
			}
			return records, err
		}
		records = append(records, rec)
	}
	return records, nil
}

// e1MaxRecords caps e1ReadUntilClosed's loop.
const e1MaxRecords = 4

// e1ExpectClosed asserts that conn reads end of file, or an error other than
// its read deadline, within the given time, and that no byte arrives first.
func e1ExpectClosed(t *testing.T, conn net.Conn, within time.Duration, why string) {
	t.Helper()
	if err := conn.SetReadDeadline(time.Now().Add(within)); err != nil {
		t.Errorf("setting a read deadline: %v", err)
		return
	}
	buf := make([]byte, 512)
	n, err := conn.Read(buf)
	if n > 0 {
		t.Errorf("%d byte(s) arrived where the connection should have closed with nothing more: %s", n, why)
		return
	}
	var nerr net.Error
	if err == nil || (errors.As(err, &nerr) && nerr.Timeout()) {
		t.Errorf("the connection was still open after %v (read: %v), want end of file or an error: %s",
			within, err, why)
	}
}

// e1Do runs fn in its own goroutine and waits for it under e1Bound.
func e1Do[T any](t *testing.T, what string, fn func() T) T {
	t.Helper()
	ch := make(chan T, 1)
	go func() { ch <- fn() }()
	select {
	case v := <-ch:
		return v
	case <-time.After(e1Bound):
		t.Fatalf("%s has not returned within %v", what, e1Bound)
		var zero T
		return zero
	}
}

// TestShutdownAnswersNoCallAfterTheFinalCommit is ADR 0033 §10, E1 (revised
// after the review of eaad27e; #82's fourth done-when; §1, §2, §4, §5;
// Assumption 11): a CREATE admitted before Shutdown is in the final commit,
// and its reply, if it arrives, is NFS3_OK; a CREATE sent after shutdown began
// is never executed or answered, and is not in the bucket. Its record is
// still unread when the server closes the connection, so the close may reset
// it and drop the first reply, which Assumption 11 accepts and this test only
// logs.
func TestShutdownAnswersNoCallAfterTheFinalCommit(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "bucket")
	st, err := store.NewLocal(dir)
	if err != nil {
		t.Fatalf("setup: store.NewLocal: %v", err)
	}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	fs, err := blobfs.New(context.Background(), blobfs.Config{
		Store:          st,
		ChunkSize:      8192,
		OwnerUID:       501,
		OwnerGID:       20,
		CommitInterval: time.Hour, // no tick: only Close commits
		Log:            log,
	})
	if err != nil {
		t.Fatalf("setup: blobfs.New: %v", err)
	}

	h := &e1Handler{
		inner:   NewServer(fs, fs.WriteVerf(), log),
		entered: make(chan struct{}),
		release: make(chan struct{}),
	}
	rpc := sunrpc.NewServer(log)
	rpc.Register(ProgramNFS, VersionNFS, h)

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("setup: listen: %v", err)
	}
	serveCtx, cancelServe := context.WithCancel(context.Background())
	go rpc.Serve(serveCtx, ln)
	t.Cleanup(func() {
		h.open()
		sctx, scancel := context.WithTimeout(context.Background(), 2*time.Second)
		_ = rpc.Shutdown(sctx)
		scancel()
		cancelServe()
		ln.Close()
	})

	addr := ln.Addr().String()
	connA, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatalf("dial A: %v", err)
	}
	t.Cleanup(func() { connA.Close() })
	connB, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatalf("dial B: %v", err)
	}
	t.Cleanup(func() { connB.Close() })

	root := []byte(fs.Root())
	const xidA, xidB uint32 = 0x3381, 0x3382

	// CREATE of "a", held in the handler.
	e1Send(t, connA, e1CreateRecord(xidA, root, "a"), "CREATE a")
	select {
	case <-h.entered:
	case <-time.After(e1Bound):
		t.Fatalf("the CREATE of %q did not reach the handler within %v", "a", e1Bound)
	}

	// Shutdown begins.
	type shutRes struct{ err error }
	shut := make(chan shutRes, 1)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), e1Bound)
		defer cancel()
		shut <- shutRes{rpc.Shutdown(ctx)}
	}()
	e1ExpectClosed(t, connB, e1Bound, "an idle connection closes once shutdown begins (ADR 0033 §1, §4; §10, E1), "+
		"which is how this test knows shutdown has begun")

	// CREATE of "b", sent after shutdown began, on the draining connection.
	e1Send(t, connA, e1CreateRecord(xidB, root, "b"), "CREATE b")

	h.open()

	recs, end := e1ReadUntilClosed(t, connA, e1Bound, "the first connection, which drains the CREATE of \"a\" "+
		"and then closes (ADR 0033 §1, §4; §10, E1)")
	for i, rec := range recs {
		if len(rec) >= 4 && binary.BigEndian.Uint32(rec[:4]) == xidB {
			t.Errorf("record %d answers xid %d, the CREATE of %q sent after shutdown began, want no record for "+
				"it: a record read after shutdown begins is never answered (ADR 0033 §1; §10, E1; NfsDurability's "+
				"LateDispatch)", i, xidB, "b")
		}
	}
	if len(recs) > 1 {
		t.Errorf("the first connection gave %d complete records before it ended, want at most one, the reply to "+
			"the CREATE of %q: no record answers the CREATE of %q (ADR 0033 §1, §4; §10, E1)", len(recs), "a", "b")
	}
	if len(recs) >= 1 {
		if st := testReplyStatus(t, recs[0], xidA); st != uint32(vfs.OK) {
			t.Errorf("the CREATE of %q answered status %d, want NFS3_OK (ADR 0033 §10, E1)", "a", st)
		}
		t.Logf("E1: the reply to the CREATE of %q arrived whole; the connection then ended with %v", "a", end)
	} else {
		t.Logf("E1: the connection ended with %v before any complete record; the close reset it and dropped the "+
			"reply to the CREATE of %q, which ADR 0033 Assumption 11 accepts", end, "a")
	}

	select {
	case r := <-shut:
		if r.err != nil {
			t.Errorf("Shutdown = %v, want nil (ADR 0033 §4 step 6; §10, E1)", r.err)
		}
	case <-time.After(e1Bound):
		t.Fatalf("Shutdown has not returned within %v (ADR 0033 §10, E1)", e1Bound)
	}
	if n := h.calls.Load(); n != 1 {
		t.Errorf("the Handler saw %d Call(s), want exactly 1: a record read after shutdown begins is never "+
			"executed (ADR 0033 §1; §10, E1)", n)
	}

	closeErr := e1Do(t, "fs.Close", func() error {
		ctx, cancel := context.WithTimeout(context.Background(), e1Bound)
		defer cancel()
		return fs.Close(ctx)
	})
	if closeErr != nil {
		t.Fatalf("fs.Close = %v, want nil: the final commit succeeds (ADR 0033 §5; §10, E1)", closeErr)
	}

	// A later process mounts the bucket.
	st2, err := store.NewLocal(dir)
	if err != nil {
		t.Fatalf("store.NewLocal over the same directory: %v", err)
	}
	fs2, err := blobfs.New(context.Background(), blobfs.Config{
		Store:          st2,
		ChunkSize:      8192,
		OwnerUID:       501,
		OwnerGID:       20,
		CommitInterval: time.Hour,
		ReadOnly:       true,
		Log:            log,
	})
	if err != nil {
		t.Fatalf("blobfs.New, read-only, over the bucket the final commit wrote: %v", err)
	}
	caller := vfs.Caller{UID: 501, GID: 20}
	lookupErr := func(name string) error {
		return e1Do(t, "Lookup "+name, func() error {
			_, _, err := fs2.Lookup(context.Background(), caller, fs2.Root(), name)
			return err
		})
	}
	if err := lookupErr("a"); err != nil {
		t.Errorf("Lookup of %q after the restart = %v, want success, whether or not its reply arrived: its change "+
			"was made before its reply was written and the drain waited for that, so the final commit holds it "+
			"(ADR 0033 §10, E1; NfsDurability's AnsweredAfterFinal)", "a", err)
	}
	if err := lookupErr("b"); !errors.Is(err, vfs.ErrNoEnt) {
		t.Errorf("Lookup of %q after the restart = %v, want vfs.ErrNoEnt: the CREATE sent after shutdown began "+
			"was never executed (ADR 0033 §1; §10, E1)", "b", err)
	}
}
