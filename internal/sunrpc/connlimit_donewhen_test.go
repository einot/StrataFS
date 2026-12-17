package sunrpc

// Clean-room test for ADR 0056, "At most 64 connections, and an idle one is
// closed after 6 minutes"
// (docs/adr/0056-at-most-64-connections-and-an-idle-one-is-closed-after-6-minutes.md),
// §9 N2, the done-when test of #119, written from §2, §3, §6 and §9 without
// reading the implementation.
//
// Covered:
//   - N2: TestConnLimitDoneWhenTheLongestIdleConnectionMakesRoom.
//
// This file uses no identifier that ADR 0056 adds, and no helper from
// connlimit_test.go: only the standard library and the helpers of
// rpc_test.go, shutdown_test.go and credential_test.go. So it builds against
// the code without the fix, where it fails (§9, The expected red run).
//
// Safety (§9): every wait is bounded at 5 s or less; the server and every
// connection are released in t.Cleanup.

import (
	"context"
	"log/slog"
	"net"
	"strings"
	"testing"
	"time"
)

// TestConnLimitDoneWhenTheLongestIdleConnectionMakesRoom is ADR 0056 §9, N2
// (§2, §3, §6): with the real values, 64 registered connections that are all
// idle do not keep a 65th out. The one idle longest is closed with no byte,
// the 65th is served, the other 63 still answer, and one eviction record is
// logged.
func TestConnLimitDoneWhenTheLongestIdleConnectionMakesRoom(t *testing.T) {
	g := newSDGate()
	g.open() // every call is answered at once

	var logged cbLogBuffer
	s := NewServer(slog.New(slog.NewTextHandler(&logged, &slog.HandlerOptions{Level: slog.LevelDebug})))
	s.Register(testProg, testVers, g.handler())
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	served := make(chan struct{})
	go func() {
		defer close(served)
		s.Serve(ctx, ln)
	}()
	t.Cleanup(func() {
		sctx, scancel := context.WithTimeout(context.Background(), 2*time.Second)
		_ = s.Shutdown(sctx)
		scancel()
		cancel()
		ln.Close()
		select {
		case <-served:
		case <-time.After(2 * time.Second):
		}
	})
	addr := ln.Addr().String()

	const limit = 64
	const firstXID, secondXID uint32 = 0x56000000, 0x56100000
	const evictMsg = "connection limit reached, closed the longest idle connection"

	// conns[i] is connection i; conns[0] is unused.
	conns := make([]net.Conn, limit+2)

	conns[1] = testDial(t, addr)
	testSend(t, conns[1], sdCall(firstXID+1))
	sdWantReply(t, conns[1], firstXID+1, "N2: connection 1's first call is answered (ADR 0056 §9, N2)")
	time.Sleep(50 * time.Millisecond)

	for i := 2; i <= limit; i++ {
		xid := firstXID + uint32(i)
		conns[i] = testDial(t, addr)
		testSend(t, conns[i], sdCall(xid))
		sdWantReply(t, conns[i], xid, "N2: each of connections 2 to 64 is served while fewer than 64 are "+
			"registered (ADR 0056 §2 step 2; §9, N2)")
	}

	xid65 := firstXID + limit + 1
	conns[limit+1] = testDial(t, addr)
	testSend(t, conns[limit+1], sdCall(xid65))
	sdWantReply(t, conns[limit+1], xid65, "N2: with 64 connections registered and all idle, a 65th is served: "+
		"the limit closes the one idle longest and registers the new one (ADR 0056 §2 step 3; §9, N2)")

	sdExpectClosed(t, conns[1], sdBound, "N2: connection 1, idle longest with no call outstanding, is the victim "+
		"the 65th connection makes, and is closed (ADR 0056 §2 step 3, §3; §9, N2)")

	for i := 2; i <= limit; i++ {
		xid := secondXID + uint32(i)
		testSend(t, conns[i], sdCall(xid))
		sdWantReply(t, conns[i], xid, "N2: only the one victim is closed, so each of connections 2 to 64 still "+
			"answers a call (ADR 0056 §2 step 3; §9, N2)")
	}

	evictions := func() []string {
		var out []string
		for _, line := range strings.Split(logged.String(), "\n") {
			if strings.Contains(line, "level=WARN") && strings.Contains(line, `msg="`+evictMsg+`"`) {
				out = append(out, line)
			}
		}
		return out
	}
	got := evictions()
	for deadline := time.Now().Add(2 * time.Second); len(got) == 0 && time.Now().Before(deadline); {
		time.Sleep(10 * time.Millisecond)
		got = evictions()
	}
	if len(got) != 1 {
		t.Fatalf("%d Warn record(s) %q were logged, want exactly 1, for the one eviction (ADR 0056 §6; §9, N2); "+
			"the log was:\n%s", len(got), evictMsg, logged.String())
	}
	for _, key := range []string{" peer=", " idle=", " limit="} {
		if !strings.Contains(got[0], key) {
			t.Errorf("the eviction record %q has no key %q, want the keys peer, idle and limit (ADR 0056 §6; §9, N2)",
				got[0], strings.Trim(key, " ="))
		}
	}
}
