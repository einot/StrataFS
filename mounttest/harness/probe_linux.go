//go:build linux

package harness

import (
	"encoding/binary"
	"errors"
	"io"
	mathrand "math/rand/v2"
	"net"
	"time"
)

// probeLimit bounds the connection of a probe, and then its answer.
const probeLimit = 5 * time.Second

// Probe says how strata is now: whether its process exists, whether its port
// accepts a connection, and whether it answers the NULL call of NFS.
func (r *Run) Probe() Facts {
	var f Facts
	if p := r.current(); p != nil {
		f.Lives = !p.hasEnded()
	}
	conn, err := net.DialTimeout("tcp4", address(r.portNow()), probeLimit)
	if err != nil {
		return f
	}
	defer conn.Close()
	f.Accepts = true
	if err := conn.SetDeadline(time.Now().Add(probeLimit)); err != nil {
		return f
	}
	f.Answers = callNull(conn) == nil
	return f
}

// callNull makes the NULL call of NFS version 3 and checks the answer. It is
// written by hand, since the suite uses no code of strata.
//
// Spec: RFC 5531 §9 (the messages) and §11 (the record marking).
func callNull(conn io.ReadWriter) error {
	const (
		lastFragment = 1 << 31
		callMark     = lastFragment | 40
		most         = 64 << 10
	)
	xid := mathrand.Uint32()
	// One record of ten words: the number of the call, CALL, version 2 of RPC,
	// program 100003 (NFS), its version 3, procedure 0 (NULL), and an empty
	// AUTH_NONE twice, for the credential and the verifier.
	words := []uint32{callMark, xid, 0, 2, 100003, 3, 0, 0, 0, 0, 0}
	var call []byte
	for _, word := range words {
		call = binary.BigEndian.AppendUint32(call, word)
	}
	if _, err := conn.Write(call); err != nil {
		return err
	}

	var reply []byte
	for {
		var head [4]byte
		if _, err := io.ReadFull(conn, head[:]); err != nil {
			return err
		}
		mark := binary.BigEndian.Uint32(head[:])
		size := int(mark &^ lastFragment)
		if size > most-len(reply) {
			return errors.New("the reply is too long")
		}
		fragment := make([]byte, size)
		if _, err := io.ReadFull(conn, fragment); err != nil {
			return err
		}
		reply = append(reply, fragment...)
		if mark&lastFragment != 0 {
			break
		}
	}
	return checkNullReply(reply, xid)
}

func checkNullReply(reply []byte, xid uint32) error {
	next := func() (uint32, bool) {
		if len(reply) < 4 {
			return 0, false
		}
		word := binary.BigEndian.Uint32(reply)
		reply = reply[4:]
		return word, true
	}
	// The number of the call, REPLY, MSG_ACCEPTED.
	for _, want := range []uint32{xid, 1, 0} {
		if got, ok := next(); !ok || got != want {
			return errors.New("the call was not accepted")
		}
	}
	// The verifier: its flavour, its length and its bytes, up to a multiple of 4.
	_, _ = next()
	length, ok := next()
	if !ok || length > 400 {
		return errors.New("the reply has no legal verifier")
	}
	padded := int(length+3) &^ 3
	if padded > len(reply) {
		return errors.New("the reply is cut off")
	}
	reply = reply[padded:]
	if status, ok := next(); !ok || status != 0 {
		return errors.New("the call did not succeed")
	}
	return nil
}
