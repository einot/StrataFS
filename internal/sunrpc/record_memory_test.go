package sunrpc

// Tests for the bound on an RPC record and for the memory a record takes as it
// arrives, written against
// docs/adr/0057-an-rpc-record-is-at-most-1-mib-and-4-kib-and-its-memory-grows-as-it-arrives.md
// §8 (What the tests show), which pins M1 to M7:
//
//	§1 maxRecord is 1<<20 + 4<<10, checked on each header before any byte of its fragment
//	§2 the record's buffer is at most claimed, and at most max(64 KiB, 2 × arrived)
//	§3 readRecord keeps its signature; rec is nil on an error; started as ADR 0056 §4
//	§5 a client past the bound gets no reply for that record, the calls admitted
//	   before are answered, and then the connection closes
//
// Record marking is RFC 5531 §11: a 4-byte big-endian header whose top bit marks
// the last fragment and whose low 31 bits give the fragment's length.
//
// No test here calls t.Parallel: M2, M3, M5 and M6 measure memory, and another
// test running beside them would add its own allocations to theirs. Allocation is
// TotalAlloc after a call minus TotalAlloc before it, the smallest of three tries
// (§8).

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"log/slog"
	"net"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"strata/internal/xdr"
)

const (
	rmWantMaxRecord = 1<<20 + 4<<10 // 1052672 bytes (ADR 0057 §1)
	rmLastFragment  = 0x80000000    // RFC 5531 §11: the last-fragment bit
	rmKiB           = 1 << 10
	rmMiB           = 1 << 20

	// rmMax is maxRecord as an int, so that the file builds whatever integer
	// type the constant has.
	rmMax = int(maxRecord)
)

// rmHeader returns a 4-byte record-marking header (RFC 5531 §11) claiming n
// bytes, with the last-fragment bit set when last is true.
func rmHeader(last bool, n uint32) []byte {
	h := n & 0x7fffffff
	if last {
		h |= rmLastFragment
	}
	var b [4]byte
	binary.BigEndian.PutUint32(b[:], h)
	return b[:]
}

// rmPattern returns n bytes in a pattern chosen by seed, so that fragments with
// different seeds are told apart if they are joined out of order.
func rmPattern(n int, seed byte) []byte {
	b := make([]byte, n)
	for i := range b {
		v := i%251 + i/251*int(seed)
		b[i] = byte(v) ^ seed
	}
	return b
}

// rmJoin concatenates its arguments into a new slice.
func rmJoin(parts ...[]byte) []byte {
	var n int
	for _, p := range parts {
		n += len(p)
	}
	out := make([]byte, 0, n)
	for _, p := range parts {
		out = append(out, p...)
	}
	return out
}

// rmResult is one measured call of readRecord.
type rmResult struct {
	rec     []byte
	started bool
	err     error
	alloc   uint64        // bytes allocated during the call, garbage included
	r       *bytes.Reader // the reader the call read from
}

// rmReadMeasured calls readRecord three times, each on a fresh reader from
// build, and returns the try that allocated least (ADR 0057 §8). The reader is
// built before the measurement starts, so its own allocation is not counted.
func rmReadMeasured(build func() *bytes.Reader) rmResult {
	var best rmResult
	for i := 0; i < 3; i++ {
		r := build()
		runtime.GC()
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		rec, started, err := readRecord(r)
		runtime.ReadMemStats(&after)
		d := after.TotalAlloc - before.TotalAlloc
		if i == 0 || d < best.alloc {
			best = rmResult{rec: rec, started: started, err: err, alloc: d, r: r}
		}
	}
	return best
}

// rmServe serves h on a random loopback port with a server from NewServer and
// releases the server in t.Cleanup. Cleanups run last-in first-out, so
// connections and held handlers a test registers after this call are released
// before the server is shut down.
func rmServe(t *testing.T, h Handler) string {
	t.Helper()
	s := NewServer(slog.New(slog.NewTextHandler(io.Discard, nil)))
	s.Register(testProg, testVers, h)

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		s.Serve(ctx, ln)
	}()
	t.Cleanup(func() {
		sctx, scancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer scancel()
		if err := s.Shutdown(sctx); err != nil {
			t.Logf("shutdown: %v", err)
		}
		cancel()
		ln.Close()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Logf("Serve did not return within 5 s of its context being cancelled")
		}
	})
	return ln.Addr().String()
}

// M1. The value (ADR 0057 §1, §8 M1).
func TestRecordMemoryMaxRecordValue(t *testing.T) {
	if maxRecord != rmWantMaxRecord {
		t.Errorf("maxRecord = %d, want %d (1<<20 + 4<<10): ADR 0057 §1 lowers the bound on a record to 1 MiB and one page of 4 KiB", maxRecord, rmWantMaxRecord)
	}
}

// M2. A header alone (ADR 0057 §2, §3, §8 M2).
func TestRecordMemoryHeaderAlone(t *testing.T) {
	data := rmHeader(true, uint32(rmMax))
	res := rmReadMeasured(func() *bytes.Reader { return bytes.NewReader(data) })

	if res.err == nil {
		t.Fatalf("readRecord returned no error for a header followed by end of file")
	}
	if !res.started {
		t.Errorf("started = false after a whole header was read: ADR 0057 §3 keeps ADR 0056 §4's meaning, so a record whose header has been read has started")
	}
	if res.rec != nil {
		t.Errorf("rec is %d bytes (cap %d) on an error, want nil (ADR 0057 §3)", len(res.rec), cap(res.rec))
	}
	if res.alloc >= 128*rmKiB {
		t.Errorf("readRecord allocated %d bytes for a header alone, want less than %d: ADR 0057 §2 says a header alone costs at most 64 KiB, because the buffer is at most the greater of 64 KiB and twice the bytes that have arrived", res.alloc, 128*rmKiB)
	}
}

// M3. A second header alone (ADR 0057 §2, §8 M3).
func TestRecordMemorySecondHeaderAlone(t *testing.T) {
	const first = 100000
	data := rmJoin(
		rmHeader(false, first),
		rmPattern(first, 0x11),
		rmHeader(true, uint32(rmMax-first)),
	)
	res := rmReadMeasured(func() *bytes.Reader { return bytes.NewReader(data) })

	if res.err == nil {
		t.Fatalf("readRecord returned no error for a record cut off after its second header")
	}
	if !res.started {
		t.Errorf("started = false after a whole fragment and a second header were read (ADR 0057 §3)")
	}
	if res.rec != nil {
		t.Errorf("rec is %d bytes (cap %d) on an error, want nil (ADR 0057 §3)", len(res.rec), cap(res.rec))
	}
	if res.alloc >= 512*rmKiB {
		t.Errorf("readRecord allocated %d bytes for %d arrived bytes and a header claiming %d more, want less than %d: ADR 0057 §2 bounds the buffer by the greater of 64 KiB and twice the bytes that have arrived, not by what a header claims", res.alloc, first, maxRecord-first, 512*rmKiB)
	}
}

// M4. A whole record is exact (ADR 0057 §2, §3, §8 M4).
func TestRecordMemoryWholeRecordIsExact(t *testing.T) {
	t.Run("three fragments", func(t *testing.T) {
		f1 := rmPattern(70001, 0x5a)
		f2 := []byte{}
		f3 := rmPattern(200003, 0xc3)
		data := rmJoin(
			rmHeader(false, uint32(len(f1))), f1,
			rmHeader(false, uint32(len(f2))), f2,
			rmHeader(true, uint32(len(f3))), f3,
		)
		want := rmJoin(f1, f2, f3)

		rec, started, err := readRecord(bytes.NewReader(data))
		if err != nil {
			t.Fatalf("readRecord: %v, want a whole record of %d bytes", err, len(want))
		}
		if !started {
			t.Errorf("started = false on success, want true (ADR 0057 §3)")
		}
		if !bytes.Equal(rec, want) {
			t.Errorf("rec is not the three fragments joined in order (len %d, want %d): ADR 0057 §3 says rec holds the record's bytes in order", len(rec), len(want))
		}
		if len(rec) != 270004 || cap(rec) != 270004 {
			t.Errorf("len(rec) = %d, cap(rec) = %d, want both 270004: ADR 0057 §2 says a record that has arrived whole has a capacity equal to its length, because the capacity is never above claimed", len(rec), cap(rec))
		}
	})

	t.Run("one fragment of 5 bytes", func(t *testing.T) {
		f := []byte{1, 2, 3, 4, 5}
		data := rmJoin(rmHeader(true, uint32(len(f))), f)

		rec, started, err := readRecord(bytes.NewReader(data))
		if err != nil {
			t.Fatalf("readRecord: %v, want a whole record of 5 bytes", err)
		}
		if !started {
			t.Errorf("started = false on success, want true (ADR 0057 §3)")
		}
		if !bytes.Equal(rec, f) {
			t.Errorf("rec = %x, want %x", rec, f)
		}
		if len(rec) != 5 || cap(rec) != 5 {
			t.Errorf("len(rec) = %d, cap(rec) = %d, want both 5: ADR 0057 §2 says the capacity is at most claimed", len(rec), cap(rec))
		}
	})
}

// M5. The bound's edges (ADR 0057 §1, §3, §8 M5).
func TestRecordMemoryBoundEdges(t *testing.T) {
	t.Run("a: one fragment of exactly maxRecord", func(t *testing.T) {
		f := rmPattern(rmMax, 0x3c)
		data := rmJoin(rmHeader(true, uint32(rmMax)), f)

		rec, started, err := readRecord(bytes.NewReader(data))
		if err != nil {
			t.Fatalf("readRecord: %v, want a whole record: ADR 0057 §1 refuses only a record longer than maxRecord (%d)", err, maxRecord)
		}
		if !started {
			t.Errorf("started = false on success, want true (ADR 0057 §3)")
		}
		if !bytes.Equal(rec, f) {
			t.Errorf("rec (len %d) is not the fragment of %d bytes that was sent", len(rec), len(f))
		}
	})

	t.Run("b: two fragments summing to exactly maxRecord", func(t *testing.T) {
		const n1 = 300000
		f1 := rmPattern(n1, 0x71)
		f2 := rmPattern(rmMax-n1, 0xe8)
		data := rmJoin(
			rmHeader(false, n1), f1,
			rmHeader(true, uint32(rmMax-n1)), f2,
		)
		want := rmJoin(f1, f2)

		rec, started, err := readRecord(bytes.NewReader(data))
		if err != nil {
			t.Fatalf("readRecord: %v, want a whole record: ADR 0057 §1 counts a record's length as the sum of its fragments, without the headers, and refuses only a sum above maxRecord (%d)", err, maxRecord)
		}
		if !started {
			t.Errorf("started = false on success, want true (ADR 0057 §3)")
		}
		if !bytes.Equal(rec, want) {
			t.Errorf("rec (len %d) is not the two fragments joined in order (len %d)", len(rec), len(want))
		}
	})

	t.Run("c: a header claiming maxRecord+1", func(t *testing.T) {
		const n = rmMax + 1
		data := rmJoin(rmHeader(true, uint32(n)), rmPattern(n, 0x96))
		res := rmReadMeasured(func() *bytes.Reader { return bytes.NewReader(data) })

		if res.err == nil {
			t.Fatalf("readRecord returned no error for a fragment of %d bytes: ADR 0057 §1 refuses a record longer than maxRecord (%d)", n, maxRecord)
		}
		if !res.started {
			t.Errorf("started = false after a header was read (ADR 0057 §3)")
		}
		if res.rec != nil {
			t.Errorf("rec is %d bytes (cap %d) on an error, want nil (ADR 0057 §3)", len(res.rec), cap(res.rec))
		}
		if got := res.r.Len(); got != n {
			t.Errorf("the reader holds %d unread bytes, want all %d data bytes: ADR 0057 §1 checks the header before it reads any byte of that fragment", got, n)
		}
		if res.alloc >= 128*rmKiB {
			t.Errorf("readRecord allocated %d bytes before refusing the header, want less than %d: ADR 0057 §7 item 2 makes the check before any allocation for the fragment", res.alloc, 128*rmKiB)
		}
	})

	t.Run("d: one byte past maxRecord in a second fragment", func(t *testing.T) {
		data := rmJoin(
			rmHeader(false, uint32(rmMax)), rmPattern(rmMax, 0x2d),
			rmHeader(true, 1), []byte{0xab},
		)
		r := bytes.NewReader(data)

		rec, started, err := readRecord(r)
		if err == nil {
			t.Fatalf("readRecord returned no error for a record of %d bytes: ADR 0057 §1 checks the record's length so far plus the length the header claims", maxRecord+1)
		}
		if !started {
			t.Errorf("started = false after a whole fragment was read (ADR 0057 §3)")
		}
		if rec != nil {
			t.Errorf("rec is %d bytes (cap %d) on an error, want nil (ADR 0057 §3)", len(rec), cap(rec))
		}
		if got := r.Len(); got != 1 {
			t.Errorf("the reader holds %d unread bytes, want 1, the byte after the second header: ADR 0057 §1 checks each header before it reads any byte of that fragment", got)
		}
	})
}

// M6. The done-when test: headers alone on 64 connections (ADR 0057 §2, §4,
// §8 M6).
func TestRecordMemoryHeadersAloneOn64Connections(t *testing.T) {
	var calls atomic.Uint32
	h := &testHandler{
		idempotent: func(uint32) bool { return true },
		call: func(context.Context, uint32, Cred, *xdr.Reader, *xdr.Writer) error {
			calls.Add(1)
			return nil
		},
	}
	addr := rmServe(t, h)

	runtime.GC()
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	base := ms.HeapAlloc

	hdr := rmHeader(true, uint32(rmMax))
	for i := 0; i < 64; i++ {
		conn := testDial(t, addr)
		testSend(t, conn, hdr)
	}
	start := time.Now()

	const limit = 16 * rmMiB
	for _, at := range []time.Duration{500 * time.Millisecond, 1500 * time.Millisecond} {
		time.Sleep(time.Until(start.Add(at)))
		runtime.GC()
		runtime.ReadMemStats(&ms)
		if ms.HeapAlloc >= base+limit {
			t.Errorf("%v after 64 connections each sent only a header claiming %d bytes, HeapAlloc grew from %d to %d, by %d bytes, want less than %d: ADR 0057 §4 bounds a client that sends only headers to 64 × 64 KiB", at, maxRecord, base, ms.HeapAlloc, ms.HeapAlloc-base, limit)
		}
	}

	if got := calls.Load(); got != 0 {
		t.Errorf("the handler was called %d times, want 0: no connection sent a whole record", got)
	}
}

// M7. What a client past the bound sees (ADR 0057 §5, §8 M7).
func TestRecordMemoryClientPastBound(t *testing.T) {
	var calls atomic.Uint32
	release := make(chan struct{})
	var releaseOnce sync.Once
	releaseHeld := func() { releaseOnce.Do(func() { close(release) }) }

	h := &testHandler{
		idempotent: func(uint32) bool { return true },
		call: func(context.Context, uint32, Cred, *xdr.Reader, *xdr.Writer) error {
			if calls.Add(1) == 1 {
				<-release
			}
			return nil
		},
	}
	addr := rmServe(t, h)
	t.Cleanup(releaseHeld)
	conn := testDial(t, addr)

	const xid uint32 = 0x57570001
	testSend(t, conn, testCallRecord(xid, testProg, testVers, testProcIdem, nil))
	time.Sleep(200 * time.Millisecond)
	testSend(t, conn, rmHeader(true, uint32(rmMax+1)))

	releaseHeld()
	deadline := time.Now().Add(5 * time.Second)

	reply, err := testTryReadReply(conn, time.Until(deadline))
	if err != nil {
		t.Fatalf("no reply arrived for the call admitted before the record past the bound: %v. ADR 0057 §5 says the connection still answers every call it admitted before, and then closes", err)
	}
	if stat, _ := testReplyHeader(t, reply, xid); stat != testAcceptSuccess {
		t.Errorf("accept_stat of the held call's reply = %d, want SUCCESS(%d)", stat, testAcceptSuccess)
	}

	// After that one reply: end of file or an error, and no further bytes.
	if err := conn.SetReadDeadline(deadline); err != nil {
		t.Fatalf("set read deadline: %v", err)
	}
	var buf [1]byte
	n, err := conn.Read(buf[:])
	switch {
	case n > 0:
		t.Errorf("the connection sent more bytes after the held call's reply: ADR 0057 §5 says the record past the bound gets no reply")
	case err == nil:
		t.Errorf("a read after the reply returned neither bytes nor an error")
	default:
		var nerr net.Error
		if errors.As(err, &nerr) && nerr.Timeout() {
			t.Errorf("the connection was still open 5 s after the held call was released: ADR 0057 §5 says it closes once every admitted call is answered")
		}
	}

	if got := calls.Load(); got != 1 {
		t.Errorf("the handler was called %d times, want 1: only the first call was a whole record", got)
	}
}
