package sunrpc

// Tests for the bounds on a call's credential and verifier, written against
// docs/adr/0044-a-credential-past-rfc-5531s-bounds-is-refused-and-mount-keeps-no-table.md
// section 1, with the test numbers of its section 5 (B1 to B3). The bounds are
// RFC 5531's: section 8.2 for the 400-byte bodies, Appendix A for AUTH_SYS.
//
// Everything is driven over a real TCP socket with the helpers of rpc_test.go.

import (
	"bytes"
	"context"
	"encoding/binary"
	"log/slog"
	"net"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"strata/internal/xdr"
)

const (
	cbAuthNone uint32 = 0 // RFC 5531 section 8.2 auth_flavor
	cbAuthSys  uint32 = 1

	cbBadCred uint32 = 1 // RFC 5531 section 9 auth_stat AUTH_BADCRED
	cbBadVerf uint32 = 3 // RFC 5531 section 9 auth_stat AUTH_BADVERF

	cbNobody uint32 = 65534

	cbUnregisteredProg uint32 = 123456
)

// cbRecord builds one complete call record, marker included, for procedure
// testProcIdem of version testVers of prog, with no arguments.
func cbRecord(xid, prog uint32, credFlavor uint32, cred []byte, verfFlavor uint32, verf []byte) []byte {
	w := xdr.NewWriter()
	w.Uint32(xid)
	w.Uint32(0) // mtype CALL
	w.Uint32(2) // RPC version
	w.Uint32(prog)
	w.Uint32(testVers)
	w.Uint32(testProcIdem)
	w.Uint32(credFlavor)
	w.Opaque(cred)
	w.Uint32(verfFlavor)
	w.Opaque(verf)
	return cbMark(w.Bytes())
}

// cbMark puts the marker of a single, last fragment before body.
func cbMark(body []byte) []byte {
	rec := make([]byte, 4+len(body))
	binary.BigEndian.PutUint32(rec[:4], uint32(len(body))|0x80000000)
	copy(rec[4:], body)
	return rec
}

// cbCut removes the last n bytes of a record and marks what is left as a
// complete record, so the server sees a short call and not a stalled one.
func cbCut(rec []byte, n int) []byte {
	return cbMark(rec[4 : len(rec)-n])
}

// cbSysBody encodes an AUTH_SYS body. count is given apart from gids so that a
// body can claim more gids than it carries.
func cbSysBody(machine string, uid, gid, count uint32, gids []uint32) []byte {
	w := xdr.NewWriter()
	w.Uint32(0) // stamp
	w.String(machine)
	w.Uint32(uid)
	w.Uint32(gid)
	w.Uint32(count)
	for _, g := range gids {
		w.Uint32(g)
	}
	return w.Bytes()
}

// cbGIDs returns n distinct gids.
func cbGIDs(n int) []uint32 {
	gids := make([]uint32, n)
	for i := range gids {
		gids[i] = 1000 + uint32(i)
	}
	return gids
}

// cbPad returns body followed by zero bytes, size bytes in all.
func cbPad(body []byte, size int) []byte {
	out := make([]byte, size)
	copy(out, body)
	return out
}

// cbGoodBody and cbGoodCred are a credential well inside every bound, and what
// the handler must be given for it.
func cbGoodBody() []byte { return cbSysBody("test-client", 501, 20, 1, []uint32{12}) }

func cbGoodCred() Cred {
	return Cred{UID: 501, GID: 20, GIDs: []uint32{12}, Machine: "test-client"}
}

// cbConnect starts a server and dials it. Each call the handler gets puts its
// Cred on the channel before it is answered. Every procedure is reported
// non-idempotent, so any reply the server does cache would be replayed.
func cbConnect(t *testing.T) (send func(rec []byte) []byte, seen chan Cred) {
	t.Helper()
	seen = make(chan Cred, 8)
	h := &testHandler{
		idempotent: func(uint32) bool { return false },
		call: func(_ context.Context, _ uint32, cred Cred, _ *xdr.Reader, _ *xdr.Writer) error {
			seen <- cred
			return nil
		},
	}
	conn := testDial(t, testServe(t, h))
	send = func(rec []byte) []byte {
		t.Helper()
		testSend(t, conn, rec)
		return testReadReply(t, conn, 5*time.Second)
	}
	return send, seen
}

// cbExpectAccepted checks that reply is a SUCCESS and that the handler was
// called once, with want.
func cbExpectAccepted(t *testing.T, reply []byte, xid uint32, seen chan Cred, want Cred) {
	t.Helper()
	if stat, _ := testReplyHeader(t, reply, xid); stat != testAcceptSuccess {
		t.Fatalf("accept_stat = %d, want SUCCESS(%d)", stat, testAcceptSuccess)
	}
	select {
	case got := <-seen:
		if got.UID != want.UID || got.GID != want.GID || got.Machine != want.Machine || !slices.Equal(got.GIDs, want.GIDs) {
			t.Errorf("the handler was given %+v, want %+v", got, want)
		}
	default:
		t.Fatal("the call was answered SUCCESS but the handler was not called")
	}
	if n := len(seen); n != 0 {
		t.Errorf("the handler was called %d times more than once for one call", n)
	}
}

// cbExpectRefused checks that reply is exactly the AUTH_ERROR denial with stat,
// and that the handler was not called.
func cbExpectRefused(t *testing.T, reply []byte, xid, stat uint32, seen chan Cred) {
	t.Helper()
	w := xdr.NewWriter()
	w.Uint32(xid)
	w.Uint32(1) // mtype REPLY
	w.Uint32(1) // reply_stat MSG_DENIED
	w.Uint32(1) // reject_stat AUTH_ERROR
	w.Uint32(stat)
	if want := w.Bytes(); !bytes.Equal(reply, want) {
		t.Errorf("reply = %x, want %x: ADR 0044 section 1 answers MSG_DENIED, AUTH_ERROR, auth_stat %d", reply, want, stat)
	}
	if n := len(seen); n != 0 {
		t.Errorf("the handler was called %d times, want 0: ADR 0044 section 1 does not execute a refused call", n)
		for len(seen) > 0 {
			<-seen
		}
	}
}

// cbExpectStillServed sends a good call on the connection a call was refused
// on. It reuses the refused call's xid: the refusal is not cached (ADR 0044
// section 1, ADR 0002 section 5), so the good call must get its own answer.
func cbExpectStillServed(t *testing.T, send func([]byte) []byte, xid uint32, seen chan Cred) {
	t.Helper()
	reply := send(cbRecord(xid, testProg, cbAuthSys, cbGoodBody(), cbAuthNone, nil))
	cbExpectAccepted(t, reply, xid, seen, cbGoodCred())
}

// cbCheckSize guards the tests' own arithmetic: a case must be past, or at,
// the bound it names and no other.
func cbCheckSize(t *testing.T, what string, body []byte, size int) {
	t.Helper()
	if len(body) != size {
		t.Fatalf("test bug: the %s body is %d bytes, want %d", what, len(body), size)
	}
}

// TestCredentialAtEachBoundIsAccepted is B1: each bound is inclusive, and the
// credential reaches the handler whole.
func TestCredentialAtEachBoundIsAccepted(t *testing.T) {
	longName := strings.Repeat("m", 255)
	tests := []struct {
		name   string
		flavor uint32
		body   []byte
		size   int
		want   Cred
	}{
		{"255-byte name and 16 gids", cbAuthSys, cbSysBody(longName, 501, 20, 16, cbGIDs(16)), 340, Cred{UID: 501, GID: 20, GIDs: cbGIDs(16), Machine: longName}},
		{"AUTH_SYS padded to 400 bytes", cbAuthSys, cbPad(cbGoodBody(), 400), 400, cbGoodCred()},
		{"AUTH_NONE of 400 bytes", cbAuthNone, cbPad(nil, 400), 400, Cred{UID: cbNobody, GID: cbNobody}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			cbCheckSize(t, "credential", tc.body, tc.size)
			send, seen := cbConnect(t)
			const xid uint32 = 0x4401
			reply := send(cbRecord(xid, testProg, tc.flavor, tc.body, cbAuthNone, nil))
			cbExpectAccepted(t, reply, xid, seen, tc.want)
		})
	}
}

// TestCredentialPastABoundIsRefused is B2: a credential one past a bound, or
// one that does not decode, is answered AUTH_BADCRED before the program is
// looked up, and the connection goes on being served.
func TestCredentialPastABoundIsRefused(t *testing.T) {
	seventeen := cbSysBody("", 501, 20, 17, cbGIDs(17))
	tests := []struct {
		name   string
		prog   uint32
		flavor uint32
		body   []byte
		size   int
	}{
		{"256-byte name", testProg, cbAuthSys, cbSysBody(strings.Repeat("m", 256), 501, 20, 0, nil), 276},
		{"17 gids", testProg, cbAuthSys, seventeen, 88},
		{"AUTH_SYS padded to 401 bytes", testProg, cbAuthSys, cbPad(cbGoodBody(), 401), 401},
		{"AUTH_NONE of 401 bytes", testProg, cbAuthNone, cbPad(nil, 401), 401},
		{"flavor 6 of 404 bytes", testProg, 6, cbPad(nil, 404), 404},
		{"gid count 0xffffffff and no gids", testProg, cbAuthSys, cbSysBody("", 501, 20, 0xffffffff, nil), 20},
		{"AUTH_SYS cut short at 8 bytes", testProg, cbAuthSys, cbPad(nil, 8), 8},
		{"17 gids to an unregistered program", cbUnregisteredProg, cbAuthSys, seventeen, 88},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			cbCheckSize(t, "credential", tc.body, tc.size)
			send, seen := cbConnect(t)
			const xid uint32 = 0x4402
			reply := send(cbRecord(xid, tc.prog, tc.flavor, tc.body, cbAuthNone, nil))
			cbExpectRefused(t, reply, xid, cbBadCred, seen)
			if t.Failed() {
				return // the call was served, so its xid may be cached
			}
			cbExpectStillServed(t, send, xid, seen)
		})
	}
}

// TestVerifierPastTheBoundIsRefused is B3: the verifier has the same 400-byte
// bound and its own auth_stat, and the credential is judged before it.
func TestVerifierPastTheBoundIsRefused(t *testing.T) {
	const xid uint32 = 0x4403

	t.Run("400 bytes is accepted", func(t *testing.T) {
		send, seen := cbConnect(t)
		reply := send(cbRecord(xid, testProg, cbAuthSys, cbGoodBody(), cbAuthNone, cbPad(nil, 400)))
		cbExpectAccepted(t, reply, xid, seen, cbGoodCred())
	})

	refused := []struct {
		name string
		rec  []byte
		stat uint32
	}{
		{"401 bytes", cbRecord(xid, testProg, cbAuthSys, cbGoodBody(), cbAuthNone, cbPad(nil, 401)), cbBadVerf},
		{"length 8 and no body", cbCut(cbRecord(xid, testProg, cbAuthSys, cbGoodBody(), cbAuthNone, cbPad(nil, 8)), 8), cbBadVerf},
		{"17 gids and 401 bytes", cbRecord(xid, testProg, cbAuthSys, cbSysBody("", 501, 20, 17, cbGIDs(17)), cbAuthNone, cbPad(nil, 401)), cbBadCred},
	}
	for _, tc := range refused {
		t.Run(tc.name, func(t *testing.T) {
			send, seen := cbConnect(t)
			reply := send(tc.rec)
			cbExpectRefused(t, reply, xid, tc.stat, seen)
			if t.Failed() {
				return // the call was served, so its xid may be cached
			}
			cbExpectStillServed(t, send, xid, seen)
		})
	}
}

// cbLogBuffer is a log destination the server's goroutines write while the
// test reads it.
type cbLogBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *cbLogBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *cbLogBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// TestRefusedCallIsNotLogged is B7: a refused call leaves nothing in the log,
// at any level (ADR 0044 section 1). The log is compared from after one good
// call to after another on the same connection, so what the server may log when
// it starts or accepts a connection does not count.
func TestRefusedCallIsNotLogged(t *testing.T) {
	seen := make(chan Cred, 8)
	h := &testHandler{
		idempotent: func(uint32) bool { return false },
		call: func(_ context.Context, _ uint32, cred Cred, _ *xdr.Reader, _ *xdr.Writer) error {
			seen <- cred
			return nil
		},
	}

	// As testServe, which discards the log.
	var logged cbLogBuffer
	s := NewServer(slog.New(slog.NewTextHandler(&logged, &slog.HandlerOptions{Level: slog.LevelDebug})))
	s.Register(testProg, testVers, h)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(func() { cancel(); ln.Close() })
	go s.Serve(ctx, ln)

	conn := testDial(t, ln.Addr().String())
	send := func(rec []byte) []byte {
		t.Helper()
		testSend(t, conn, rec)
		return testReadReply(t, conn, 5*time.Second)
	}

	cbExpectStillServed(t, send, 1, seen)
	before := logged.String()

	longName := cbSysBody(strings.Repeat("m", 256), 501, 20, 0, nil)
	manyGIDs := cbSysBody("", 501, 20, 17, cbGIDs(17))
	cbExpectRefused(t, send(cbRecord(2, testProg, cbAuthSys, longName, cbAuthNone, nil)), 2, cbBadCred, seen)
	cbExpectRefused(t, send(cbRecord(3, testProg, cbAuthSys, manyGIDs, cbAuthNone, nil)), 3, cbBadCred, seen)
	cbExpectRefused(t, send(cbRecord(4, testProg, cbAuthSys, cbGoodBody(), cbAuthNone, cbPad(nil, 401))), 4, cbBadVerf, seen)

	// Read before the connection closes, which may log a line of its own.
	cbExpectStillServed(t, send, 5, seen)
	if after := logged.String(); after != before {
		t.Errorf("the log went from %q to %q over three refused calls, want no change: ADR 0044 section 1 logs nothing", before, after)
	}
}
