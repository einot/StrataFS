//go:build unix

package main

// Clean-room tests of runMount, part K9e of ADR 0069, written without reading the
// implementation, from
// docs/adr/0069-the-new-backend-answers-each-call-from-one-view-and-a-read-waits-while-the-store-is-away.md:
// section 16 (the order of the steps), section 17 (a --max-dirty that is too small), section
// 19 (start, run and stop), section 20 (the refusals of a mount) and section 25 (the tests on
// signals); docs/adr/0043-a-claim-to-be-root-is-squashed-unless-the-operator-allows-it.md
// section 3 (the records about root squash); and issue 352 (a log that nobody reads). The
// wire is that of RFC 5531 and RFC 1813.
//
// No test mounts anything. Each one serves on 127.0.0.1 and a port that the system chooses,
// and speaks to it over TCP. No test runs in parallel, since a signal reaches every run.

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"os/signal"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"strata/internal/policy"
	"strata/internal/xdr"
)

const (
	mt69StepsRef  = "ADR 0069 section 16, The order"
	mt69StopRef   = "ADR 0069 section 19, The stop, and What the operator reads"
	mt69SignalRef = "ADR 0069 section 19, Signals; section 25, The tests of K9e on signals"
	mt69TextRef   = "ADR 0069 section 20"
	mt69DirtyRef  = "ADR 0069 section 17, A --max-dirty that is too small for the filesystem"
	mt69SquashRef = "ADR 0069 section 16, step 9; ADR 0043 section 3"
	mt69PipeRef   = "ADR 0069 section 19, a mount takes SIGPIPE; issue 352"

	mt69Opened   = "filesystem opened"
	mt69SquashOn = "root squash is on: a client claiming uid or gid 0 acts as nobody"
	mt69Stopping = "shutting down, committing"
	mt69Counters = "block layer counters"
	mt69Clean    = "clean shutdown"

	mt69ServingLine = "strata is serving NFSv3 on "

	mt69NFS   = 100003
	mt69Mount = 100005
)

// mt69Event is one record of the log, or one write to stderr with its text as the message.
type mt69Event struct {
	printed bool
	level   slog.Level
	message string
	attrs   []slog.Attr
}

// mt69Log keeps what a run logs and prints, in one order.
type mt69Log struct {
	mu      sync.Mutex
	events  []mt69Event
	addr    string        // where the run serves, once serving is closed
	serving chan struct{} // closed when the address was printed
	onFirst func()        // runs at the first write to stderr, unless it is nil
	wrote   bool
}

var mt69Serving = regexp.MustCompile(mt69ServingLine + `(127\.0\.0\.1:[0-9]+)[^0-9]`)

func (l *mt69Log) Write(p []byte) (int, error) {
	l.mu.Lock()
	first := !l.wrote
	l.wrote = true
	l.events = append(l.events, mt69Event{printed: true, message: string(p)})
	if l.addr == "" {
		if m := mt69Serving.FindStringSubmatch(l.textLocked()); m != nil {
			l.addr = m[1]
			close(l.serving)
		}
	}
	l.mu.Unlock()
	if first && l.onFirst != nil {
		l.onFirst()
	}
	return len(p), nil
}

func (l *mt69Log) textLocked() string {
	var text strings.Builder
	for _, e := range l.events {
		if e.printed {
			text.WriteString(e.message)
		}
	}
	return text.String()
}

// text is everything that was printed to stderr.
func (l *mt69Log) text() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.textLocked()
}

// order is every record as its level and message, and each group of writes to stderr as
// "printed".
func (l *mt69Log) order() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	var all []string
	for i, e := range l.events {
		if !e.printed {
			all = append(all, e.level.String()+" "+e.message)
		} else if i == 0 || !l.events[i-1].printed {
			all = append(all, "printed")
		}
	}
	return all
}

// records returns the records whose message begins with prefix.
func (l *mt69Log) records(prefix string) []mt69Event {
	l.mu.Lock()
	defer l.mu.Unlock()
	var found []mt69Event
	for _, e := range l.events {
		if !e.printed && strings.HasPrefix(e.message, prefix) {
			found = append(found, e)
		}
	}
	return found
}

// mt69Handler writes the records from Info on to a mt69Log. The one of version_test.go has
// no lock.
type mt69Handler struct {
	log   *mt69Log
	attrs []slog.Attr
}

func (h mt69Handler) Enabled(_ context.Context, level slog.Level) bool {
	return level >= slog.LevelInfo
}

func (h mt69Handler) Handle(_ context.Context, r slog.Record) error {
	attrs := slices.Clone(h.attrs)
	r.Attrs(func(a slog.Attr) bool {
		attrs = append(attrs, a)
		return true
	})
	h.log.mu.Lock()
	defer h.log.mu.Unlock()
	h.log.events = append(h.log.events, mt69Event{level: r.Level, message: r.Message, attrs: attrs})
	return nil
}

func (h mt69Handler) WithAttrs(attrs []slog.Attr) slog.Handler {
	h.attrs = slices.Concat(h.attrs, attrs)
	return h
}

func (h mt69Handler) WithGroup(string) slog.Handler { return h }

// mt69Run is one runMount in a goroutine of its own. err and panicked are set before done
// is closed.
type mt69Run struct {
	log      *mt69Log
	cancel   context.CancelFunc
	done     chan struct{}
	err      error
	panicked any
	what     string
}

// mt69StartWith starts runMount with args. If atFirstLine is true, the first write to stderr
// ends the context. The end of the test ends the run, and waits for it.
func mt69StartWith(t *testing.T, atFirstLine bool, args ...string) *mt69Run {
	t.Helper()
	plan := mt69Plan(t, append([]string{"--listen", "127.0.0.1:0"}, args...)...)
	ctx, cancel := context.WithCancel(context.Background())
	run := &mt69Run{log: &mt69Log{serving: make(chan struct{})}, cancel: cancel, done: make(chan struct{}), what: fmt.Sprintf("runMount with %q", args)}
	if atFirstLine {
		run.log.onFirst = cancel
	}
	go func() {
		defer close(run.done)
		defer func() { run.panicked = recover() }()
		run.err = runMount(ctx, plan, run.log, slog.New(mt69Handler{log: run.log}))
	}()
	t.Cleanup(func() {
		cancel()
		select {
		case <-run.done:
		case <-time.After(flags49Bound):
			t.Errorf("cleanup: %s has not returned %v after the end of its context", run.what, flags49Bound)
		}
	})
	return run
}

func mt69Start(t *testing.T, args ...string) *mt69Run {
	t.Helper()
	return mt69StartWith(t, false, args...)
}

// wait waits for the end of the run, and returns its error. It never ends the run itself.
func (r *mt69Run) wait(t *testing.T) error {
	t.Helper()
	select {
	case <-r.done:
	case <-time.After(flags49Bound):
		t.Fatalf("%s has not returned within %v. Its events: %q", r.what, flags49Bound, r.log.order())
	}
	if r.panicked != nil {
		t.Fatalf("%s panicked with %v", r.what, r.panicked)
	}
	return r.err
}

// address waits until the run serves, asks it procedure 0 so that step 12 has begun, and
// returns where it serves.
func (r *mt69Run) address(t *testing.T) string {
	t.Helper()
	select {
	case <-r.log.serving:
	case <-r.done:
		t.Fatalf("%s returned %v and did not serve. Its events: %q", r.what, r.wait(t), r.log.order())
	case <-time.After(flags49Bound):
		t.Fatalf("%s has not printed its address within %v. Its events: %q", r.what, flags49Bound, r.log.order())
	}
	r.log.mu.Lock()
	addr := r.log.addr
	r.log.mu.Unlock()
	conn := mt69Dial(t, addr)
	mt69Call(t, conn, 501, 20, mt69NFS, 0, nil)
	conn.Close()
	return addr
}

// wantClean waits for the end, and requires that it was a clean stop.
func (r *mt69Run) wantClean(t *testing.T, ref string) {
	t.Helper()
	if err := r.wait(t); err != nil {
		t.Errorf("%s = %v, want nil after a clean stop (%s)", r.what, err, ref)
	}
	if n := len(r.log.records(mt69Clean)); n != 1 {
		t.Errorf("%s logged %q %d times, want once (%s). Its events: %q", r.what, mt69Clean, n, ref, r.log.order())
	}
}

// stop ends the context of a run that serves, and requires a clean stop.
func (r *mt69Run) stop(t *testing.T) {
	t.Helper()
	r.cancel()
	r.wantClean(t, mt69StopRef)
}

// wantFailure requires that the run ends by itself with an error, prints nothing and has no
// clean shutdown. It returns the error.
func (r *mt69Run) wantFailure(t *testing.T, ref string) error {
	t.Helper()
	select {
	case <-r.log.serving:
		t.Fatalf("%s serves, want an error (%s)", r.what, ref)
	case <-r.done:
	case <-time.After(flags49Bound):
	}
	err := r.wait(t)
	if err == nil {
		t.Fatalf("%s = nil, want an error (%s)", r.what, ref)
	}
	if text := r.log.text(); text != "" {
		t.Errorf("%s printed %q before it failed, want nothing (%s)", r.what, text, ref)
	}
	if len(r.log.records(mt69Clean)) != 0 {
		t.Errorf("%s logged %q and failed with %v, want no such record (%s)", r.what, mt69Clean, err, ref)
	}
	return err
}

// wantText is wantFailure with exactly this error, which is no usageError.
func (r *mt69Run) wantText(t *testing.T, ref, text string) error {
	t.Helper()
	err := r.wantFailure(t, ref)
	if err.Error() != text {
		t.Errorf("%s: the error\n  got  %q\n  want %q\n(%s)", r.what, err.Error(), text, ref)
	}
	mt69WantNoUsage(t, r.what, ref, err)
	return err
}

// wantPrefix is wantFailure with an error that begins with prefix and says more.
func (r *mt69Run) wantPrefix(t *testing.T, ref, prefix string) {
	t.Helper()
	err := r.wantFailure(t, ref)
	if !strings.HasPrefix(err.Error(), prefix) || len(err.Error()) == len(prefix) {
		t.Errorf("%s: the error\n  got  %q\n  want one that begins with %q and says more\n(%s)", r.what, err.Error(), prefix, ref)
	}
	mt69WantNoUsage(t, r.what, ref, err)
}

// mt69Make makes a filesystem whose root directory belongs to 501:20, also if the test runs
// as root.
func mt69Make(t *testing.T, dir, keyPath string, extra ...string) {
	t.Helper()
	cr67Make(t, dir, keyPath, append([]string{"--uid", "501", "--gid", "20"}, extra...)...)
}

// mt69Dial connects to a run. The end of the test closes the connection.
func mt69Dial(t *testing.T, addr string) net.Conn {
	t.Helper()
	conn, err := net.DialTimeout("tcp", addr, flags49Bound)
	if err != nil {
		t.Fatalf("connecting to %s: %v", addr, err)
	}
	t.Cleanup(func() { conn.Close() })
	if err := conn.SetDeadline(time.Now().Add(flags49Bound)); err != nil {
		t.Fatalf("setup: SetDeadline: %v", err)
	}
	return conn
}

// mt69XID is the transaction id of the last call.
var mt69XID atomic.Uint32

// mt69Call sends one call of version 3 of a program, and returns the reader at the result of
// its accepted reply (RFC 5531 sections 9 and 11). Each call has an xid of its own: a second
// CREATE with the same xid on one connection is a retransmission, which gets the remembered
// reply of the first one and does nothing (ADR 0002 section 2).
func mt69Call(t *testing.T, conn net.Conn, uid, gid, program, procedure uint32, args func(w *xdr.Writer)) *xdr.Reader {
	t.Helper()
	xid := mt69XID.Add(1)
	cred := xdr.NewWriter()
	cred.Uint32(0)
	cred.String("mt69")
	cred.Uint32(uid)
	cred.Uint32(gid)
	cred.Uint32(0)

	w := xdr.NewWriter()
	for _, v := range []uint32{xid, 0, 2, program, 3, procedure, 1} {
		w.Uint32(v)
	}
	w.Opaque(cred.Bytes())
	w.Uint32(0)
	w.Uint32(0)
	if args != nil {
		args(w)
	}
	body := w.Bytes()
	record := binary.BigEndian.AppendUint32(nil, 0x80000000|uint32(len(body)))
	if _, err := conn.Write(append(record, body...)); err != nil {
		t.Fatalf("sending procedure %d of program %d: %v", procedure, program, err)
	}

	var reply []byte
	for last := false; !last; {
		var head [4]byte
		if _, err := io.ReadFull(conn, head[:]); err != nil {
			t.Fatalf("reading the reply of procedure %d of program %d: %v", procedure, program, err)
		}
		mark := binary.BigEndian.Uint32(head[:])
		last = mark&0x80000000 != 0
		size := mark & 0x7fffffff
		if size > 1<<20 {
			t.Fatalf("the reply of procedure %d of program %d has a fragment of %d bytes", procedure, program, size)
		}
		fragment := make([]byte, size)
		if _, err := io.ReadFull(conn, fragment); err != nil {
			t.Fatalf("reading the reply of procedure %d of program %d: %v", procedure, program, err)
		}
		reply = append(reply, fragment...)
	}
	r := xdr.NewReader(reply)
	for i, want := range []uint32{xid, 1, 0, 0, 0, 0} {
		if got := r.Uint32(); r.Err() != nil || got != want {
			t.Fatalf("word %d of the reply of procedure %d of program %d is %d (%v), want %d (RFC 5531 section 9)", i, procedure, program,
				got, r.Err(), want)
		}
	}
	return r
}

// mt69MNT asks for the handle of an export, and returns the status and the handle.
func mt69MNT(t *testing.T, conn net.Conn, path string) (uint32, []byte) {
	t.Helper()
	r := mt69Call(t, conn, 501, 20, mt69Mount, 1, func(w *xdr.Writer) { w.String(path) })
	status := r.Uint32()
	if r.Err() != nil {
		t.Fatalf("the reply of MNT of %q: %v", path, r.Err())
	}
	if status != 0 {
		return status, nil
	}
	handle := bytes.Clone(r.Opaque())
	for n := r.Uint32(); n > 0 && r.Err() == nil; n-- {
		r.Uint32()
	}
	if r.Err() != nil || len(handle) == 0 {
		t.Fatalf("the reply of MNT of %q has a handle of %d bytes, and reading it gives %v (RFC 1813 section 5.2.1)", path, len(handle), r.Err())
	}
	return status, handle
}

// mt69S3 starts an S3 store that a test answers for, with credentials for it, and returns
// the arguments that lead to it.
func mt69S3(t *testing.T, handler http.HandlerFunc) []string {
	t.Helper()
	t.Setenv("AWS_ACCESS_KEY_ID", "mt69")
	t.Setenv("AWS_SECRET_ACCESS_KEY", "mt69-secret")
	t.Setenv("AWS_SESSION_TOKEN", "")
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	return []string{"--bucket", "s3://b", "--endpoint", server.URL, "--path-style"}
}

// TestMt69ServeAndStop is test 8: the records and the printed lines of a run in their
// order, and an unchanged bucket.
func TestMt69ServeAndStop(t *testing.T) {
	dir := t.TempDir() + "/bucket"
	mt69Make(t, dir, "")
	before := cr67Tree(t, dir)
	run := mt69Start(t, "--bucket", dir)
	run.address(t)
	run.stop(t)

	want := []string{"INFO " + mt69Opened, "INFO " + mt69SquashOn, "printed", "INFO " + mt69Stopping, "INFO " + mt69Counters, "INFO " + mt69Clean}
	if got := run.log.order(); !slices.Equal(got, want) {
		t.Errorf("%s did\n  %q\nwant\n  %q\n(%s)", run.what, got, want, mt69StopRef)
	}
	for _, e := range run.log.records(mt69Stopping) {
		if len(e.attrs) != 1 || e.attrs[0].Key != "limit" || e.attrs[0].Value.Kind() != slog.KindDuration ||
			e.attrs[0].Value.Duration() != 70*time.Second {
			t.Errorf("the record %q has the attributes %v, want only limit=1m10s (%s)", mt69Stopping, e.attrs, mt69StopRef)
		}
	}
	for _, e := range run.log.records(mt69Clean) {
		if len(e.attrs) != 0 {
			t.Errorf("the record %q has the attributes %v, want none (%s)", mt69Clean, e.attrs, mt69StopRef)
		}
	}
	cr67WantSame(t, run.what, mt69StepsRef, dir, before)
}

// TestMt69PrintedLines is test 9: the lines are those of printMountInstructions, and no
// others.
func TestMt69PrintedLines(t *testing.T) {
	dir := t.TempDir() + "/bucket"
	mt69Make(t, dir, "")
	for _, readOnly := range []bool{false, true} {
		t.Run(fmt.Sprintf("read-only %v", readOnly), func(t *testing.T) {
			args := []string{"--bucket", dir, "--export", "/data"}
			if readOnly {
				args = append(args, "--read-only")
			}
			run := mt69Start(t, args...)
			host, port, err := net.SplitHostPort(run.address(t))
			if err != nil {
				t.Fatalf("%s: the address: %v", run.what, err)
			}
			run.stop(t)
			var want bytes.Buffer
			printMountInstructions(&want, host, port, "/data", readOnly)
			if got := run.log.text(); got != want.String() {
				t.Errorf("%s printed\n%s\nwant\n%s\n(%s, step 11)", run.what, got, want.String(), mt69StepsRef)
			}
		})
	}
}

// TestMt69RootWarnings is test 10: the two warnings about root.
func TestMt69RootWarnings(t *testing.T) {
	base := t.TempDir()
	mt69Make(t, base+"/user", "")
	cr67Make(t, base+"/root", "", "--uid", "0", "--gid", "20")
	for _, tc := range []struct {
		name    string
		args    []string
		warning string
		squash  int // how many records say that root squash is on
	}{
		{"--allow-root", []string{"--bucket", base + "/user", "--allow-root"}, "root squash is off (--allow-root)", 0},
		{"a root directory of uid 0", []string{"--bucket", base + "/root"}, "the root directory belongs to uid 0", 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			run := mt69Start(t, tc.args...)
			run.address(t)
			run.stop(t)
			if found := run.log.records(tc.warning); len(found) != 1 || found[0].level != slog.LevelWarn {
				t.Errorf("%s has the records %+v that begin with %q, want one at Warn (%s). Its events: %q", run.what, found, tc.warning,
					mt69SquashRef, run.log.order())
			}
			if n := len(run.log.records(mt69SquashOn)); n != tc.squash {
				t.Errorf("%s logged %q %d times, want %d (%s)", run.what, mt69SquashOn, n, tc.squash, mt69SquashRef)
			}
		})
	}
}

// TestMt69Programs is the part of test 11 on the two programs and the export.
func TestMt69Programs(t *testing.T) {
	dir := t.TempDir() + "/bucket"
	mt69Make(t, dir, "")
	run := mt69Start(t, "--bucket", dir, "--export", "/data")
	conn := mt69Dial(t, run.address(t))
	for _, program := range []uint32{mt69NFS, mt69Mount} {
		mt69Call(t, conn, 501, 20, program, 0, nil)
	}
	if status, _ := mt69MNT(t, conn, "/data"); status != 0 {
		t.Errorf("MNT of the export /data has the status %d, want 0 (%s, step 8)", status, mt69StepsRef)
	}
	if status, _ := mt69MNT(t, conn, "/other"); status == 0 {
		t.Errorf("MNT of /other, where the export is /data, has the status 0, want another one (%s, step 8)", mt69StepsRef)
	}
	conn.Close()
	run.stop(t)
}

// TestMt69Access is the part of test 11 on ACCESS: what a client that claims to be root may
// do with a root directory of another user, for MODIFY and EXTEND.
func TestMt69Access(t *testing.T) {
	dir := t.TempDir() + "/bucket"
	mt69Make(t, dir, "")
	const change = 0x0c
	for _, tc := range []struct {
		flags []string
		want  uint32
	}{
		{nil, 0},
		{[]string{"--allow-root"}, change},
		{[]string{"--allow-root", "--read-only"}, 0},
	} {
		t.Run(strings.Join(tc.flags, " "), func(t *testing.T) {
			run := mt69Start(t, append([]string{"--bucket", dir}, tc.flags...)...)
			conn := mt69Dial(t, run.address(t))
			status, handle := mt69MNT(t, conn, "/")
			if status != 0 {
				t.Fatalf("%s: MNT of / has the status %d, want 0", run.what, status)
			}
			r := mt69Call(t, conn, 0, 0, mt69NFS, 4, func(w *xdr.Writer) {
				w.Opaque(handle)
				w.Uint32(0x3f)
			})
			status = r.Uint32()
			if r.Bool() {
				r.Skip(84)
			}
			bits := r.Uint32()
			if status != 0 || r.Err() != nil {
				t.Fatalf("%s: ACCESS has the status %d, and reading the reply gives %v, want 0 and nil", run.what, status, r.Err())
			}
			if bits&change != tc.want {
				t.Errorf("%s: ACCESS as uid 0 gives %#x, so %#x of the bits %#x, want %#x (%s)", run.what, bits, bits&change, change, tc.want,
					mt69SquashRef)
			}
			conn.Close()
			run.stop(t)
		})
	}
}

// TestMt69Encrypted is test 12: the key file decides whether the filesystem is opened as an
// encrypted one, and a refusal has its exact text.
func TestMt69Encrypted(t *testing.T) {
	base := t.TempDir()
	key := cr67PutKey(t, base+"/key", "right")
	other := cr67PutKey(t, base+"/other", "wrong")
	letters := base + "/letters"
	cr67WriteFile(t, letters, []byte("abcdefghijklmnopqrstuvwxyzABCDEF"), 0o600)
	keyed, plain := base+"/keyed", base+"/plain"
	mt69Make(t, keyed, key)
	mt69Make(t, plain, "")

	t.Run("the right key", func(t *testing.T) {
		run := mt69Start(t, "--bucket", keyed, "--key-file", key)
		run.address(t)
		run.stop(t)
	})
	for _, tc := range []struct {
		name string
		args []string
		text string
		is   error
	}{
		{"no key", []string{"--bucket", keyed}, "local:" + keyed +
			": the filesystem is encrypted, and no key was given; give --key-file PATH", policy.ErrKeyMissing},
		{"another key", []string{"--bucket", keyed, "--key-file", other}, "local:" + keyed + ": " + policy.ErrKeyMismatch.Error(), policy.ErrKeyMismatch},
		{"a key of letters", []string{"--bucket", keyed, "--key-file", letters}, "local:" + keyed + ": " + policy.ErrKeyMismatch.Error(), policy.ErrKeyMismatch},
		{"a needless key", []string{"--bucket", plain, "--key-file", key}, "local:" + plain + ": " + policy.ErrKeyNotUsed.Error(), policy.ErrKeyNotUsed},
	} {
		t.Run(tc.name, func(t *testing.T) {
			before := cr67Tree(t, base)
			run := mt69Start(t, tc.args...)
			if err := run.wantText(t, mt69TextRef, tc.text); !errors.Is(err, tc.is) {
				t.Errorf("%s: the error %q does not match %q (%s)", run.what, err, tc.is, mt69TextRef)
			}
			cr67WantSame(t, run.what, mt69StepsRef, base, before)
		})
	}
}

// TestMt69KeyFileComesFirst is test 13: step 4 fails before step 5 looks at the bucket.
func TestMt69KeyFileComesFirst(t *testing.T) {
	t.Run("a directory that is missing", func(t *testing.T) {
		base := t.TempDir()
		key := base + "/key"
		cr67WriteFile(t, key, bytes.Repeat([]byte{7}, 31), 0o600)
		run := mt69Start(t, "--bucket", base+"/missing", "--key-file", key)
		run.wantText(t, mt69StepsRef, "the key file "+strconv.QuoteToASCII(key)+" has 31 bytes, and a key file has exactly 32")
		cr67WantGone(t, run.what, mt69StepsRef, base+"/missing")
	})
	t.Run("an S3 bucket", func(t *testing.T) {
		var requests atomic.Int64
		args := mt69S3(t, func(w http.ResponseWriter, _ *http.Request) {
			requests.Add(1)
			w.WriteHeader(http.StatusForbidden)
		})
		key := t.TempDir() + "/missing"
		run := mt69Start(t, append(args, "--key-file", key)...)
		run.wantPrefix(t, mt69StepsRef, "the key file "+strconv.QuoteToASCII(key)+" cannot be read: ")
		if n := requests.Load(); n != 0 {
			t.Errorf("%s sent %d requests, want none before the key file was read (%s)", run.what, n, mt69StepsRef)
		}
	})
}

// TestMt69NoDirectory is test 14: a mount makes no directory, and says how to make a
// filesystem. Every other error of step 5 begins with "bucket: ".
func TestMt69NoDirectory(t *testing.T) {
	for _, extra := range [][]string{nil, {"--read-only"}} {
		t.Run("missing "+strings.Join(extra, " "), func(t *testing.T) {
			base := t.TempDir()
			dir := base + "/missing"
			before := cr67Tree(t, base)
			run := mt69Start(t, append([]string{"--bucket", dir}, extra...)...)
			run.wantText(t, mt69TextRef, "the directory "+strconv.QuoteToASCII(dir)+
				` of the bucket does not exist; check the path, or make a filesystem there with "strata admin create"`)
			cr67WantSame(t, run.what, mt69StepsRef, base, before)
		})
	}
	t.Run("a file", func(t *testing.T) {
		base := t.TempDir()
		cr67WriteFile(t, base+"/file", []byte("x"), 0o644)
		before := cr67Tree(t, base)
		run := mt69Start(t, "--bucket", base+"/file")
		run.wantPrefix(t, mt69TextRef, "bucket: ")
		cr67WantSame(t, run.what, mt69StepsRef, base, before)
	})
	t.Run("no credentials", func(t *testing.T) {
		args := mt69S3(t, func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusForbidden) })
		t.Setenv("AWS_ACCESS_KEY_ID", "")
		t.Setenv("AWS_SECRET_ACCESS_KEY", "")
		mt69Start(t, args...).wantPrefix(t, mt69TextRef, "bucket: ")
	})
}

// TestMt69EmptyDirectory is test 15: a mount makes no filesystem.
func TestMt69EmptyDirectory(t *testing.T) {
	dir := cr67Mkdir(t, t.TempDir()+"/bucket")
	before := cr67Tree(t, dir)
	run := mt69Start(t, "--bucket", dir)
	run.wantText(t, mt69TextRef, "local:"+dir+` holds no filesystem; make one with "strata admin create"`)
	cr67WantSame(t, run.what, mt69StepsRef, dir, before)
}

// TestMt69MaxDirty is test 16: the least --max-dirty follows from the largest chunk of the
// filesystem, and is rounded up to whole MiB.
func TestMt69MaxDirty(t *testing.T) {
	base := t.TempDir()
	for _, tc := range []struct{ chunk, given, least string }{
		{"16384", "32", "70"},
		{"1025", "10", "11"},
		{"1024", "9", "10"},
	} {
		t.Run("chunks of "+tc.chunk+" KiB", func(t *testing.T) {
			dir := base + "/" + tc.chunk
			var extra []string
			if tc.chunk != "1024" {
				extra = []string{"--chunk-size", tc.chunk}
			}
			mt69Make(t, dir, "", extra...)
			run := mt69Start(t, "--bucket", dir, "--max-dirty", tc.given)
			run.wantText(t, mt69DirtyRef, "--max-dirty "+tc.given+" is too small for this filesystem: give at least "+tc.least)
		})
	}
	t.Run("the least one", func(t *testing.T) {
		dir := base + "/least"
		mt69Make(t, dir, "")
		run := mt69Start(t, "--bucket", dir, "--max-dirty", "10")
		run.address(t)
		run.stop(t)
	})
}

// TestMt69AddressInUse is test 17: a run that cannot listen goes through the stop, so the
// counters are logged, and the stop is not called clean.
func TestMt69AddressInUse(t *testing.T) {
	dir := t.TempDir() + "/bucket"
	mt69Make(t, dir, "")
	held, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("setup: Listen: %v", err)
	}
	defer held.Close()
	addr := held.Addr().String()
	run := mt69Start(t, "--bucket", dir, "--listen", addr)
	run.wantPrefix(t, mt69StepsRef, "listen on "+addr+": ")
	if n := len(run.log.records(mt69Counters)); n != 1 {
		t.Errorf("%s logged %q %d times, want once, since every end after step 8 goes through the stop (%s). Its events: %q", run.what,
			mt69Counters, n, mt69StepsRef, run.log.order())
	}
}

// TestMt69EndDuringOpen is the first half of test 18: the context ends while the store
// holds a request of Open.
func TestMt69EndDuringOpen(t *testing.T) {
	arrived, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	args := mt69S3(t, func(_ http.ResponseWriter, r *http.Request) {
		once.Do(func() { close(arrived) })
		select {
		case <-r.Context().Done():
		case <-release:
		}
	})
	// This runs before the cleanup that closes the server, which waits for its requests.
	t.Cleanup(func() { close(release) })
	run := mt69Start(t, args...)
	select {
	case <-arrived:
	case <-run.done:
		t.Fatalf("%s returned %v and sent no request", run.what, run.wait(t))
	case <-time.After(flags49Bound):
		t.Fatalf("%s has sent no request within %v", run.what, flags49Bound)
	}
	run.cancel()
	run.wantFailure(t, mt69SignalRef)
}

// TestMt69EndBeforeItServes is the second half of test 18: the context ends between Open
// and step 12. The steps go on, and the clean stop follows.
func TestMt69EndBeforeItServes(t *testing.T) {
	dir := t.TempDir() + "/bucket"
	mt69Make(t, dir, "")
	run := mt69StartWith(t, true, "--bucket", dir)
	run.wantClean(t, mt69SignalRef)
	select {
	case <-run.log.serving:
	default:
		t.Fatalf("%s printed no address, want all lines of step 11 (%s). Its events: %q", run.what, mt69SignalRef, run.log.order())
	}
	host, port, err := net.SplitHostPort(run.log.addr)
	if err != nil {
		t.Fatalf("%s: the address: %v", run.what, err)
	}
	var want bytes.Buffer
	printMountInstructions(&want, host, port, "/", false)
	if got := run.log.text(); got != want.String() {
		t.Errorf("%s printed\n%s\nwant\n%s\n(%s)", run.what, got, want.String(), mt69SignalRef)
	}
}

// TestMt69Signals is test 19: a real signal to the process stops a run that serves. The test
// asks for both signals first, so that a build that does not take them does not end the test
// program.
func TestMt69Signals(t *testing.T) {
	dir := t.TempDir() + "/bucket"
	mt69Make(t, dir, "")
	for _, sig := range []syscall.Signal{syscall.SIGTERM, syscall.SIGINT} {
		t.Run(sig.String(), func(t *testing.T) {
			taken := make(chan os.Signal, 4)
			signal.Notify(taken, syscall.SIGINT, syscall.SIGTERM)
			defer signal.Stop(taken)
			run := mt69Start(t, "--bucket", dir)
			run.address(t)
			if err := syscall.Kill(os.Getpid(), sig); err != nil {
				t.Fatalf("setup: Kill: %v", err)
			}
			select {
			case <-taken:
			case <-time.After(flags49Bound):
				t.Fatalf("setup: %v has not reached the process within %v", sig, flags49Bound)
			}
			run.wantClean(t, mt69SignalRef)
		})
	}
}

// mt69HoldS3 is an ad70S3 that can do conditional writes, and that holds each GET between
// hold and release.
type mt69HoldS3 struct {
	inner   *ad70S3
	writes  sync.Mutex // held over the check of a condition and its write
	holding atomic.Bool

	heldOnce    sync.Once
	held        chan struct{} // closed when a GET is held
	releaseOnce sync.Once
	released    chan struct{} // closed by release
}

func (s *mt69HoldS3) hold() { s.holding.Store(true) }

func (s *mt69HoldS3) release() { s.releaseOnce.Do(func() { close(s.released) }) }

func (s *mt69HoldS3) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet && s.holding.Load() {
		s.heldOnce.Do(func() { close(s.held) })
		select {
		case <-s.released:
		case <-r.Context().Done():
			return
		}
	}
	if r.Method == http.MethodGet || r.Method == http.MethodHead {
		s.inner.ServeHTTP(w, r)
		return
	}
	s.writes.Lock()
	defer s.writes.Unlock()
	if r.Method == http.MethodPut && !s.permits(r) {
		io.Copy(io.Discard, r.Body)
		w.WriteHeader(http.StatusPreconditionFailed)
		io.WriteString(w, "<Error><Code>PreconditionFailed</Code></Error>")
		return
	}
	r.Header.Del("If-Match")
	r.Header.Del("If-None-Match")
	s.inner.ServeHTTP(w, r)
}

// permits says whether the object is as the condition of a PUT wants it. The caller holds
// writes.
func (s *mt69HoldS3) permits(r *http.Request) bool {
	key := strings.TrimPrefix(strings.TrimPrefix(r.URL.Path, "/strata-test"), "/")
	s.inner.mu.Lock()
	defer s.inner.mu.Unlock()
	b, there := s.inner.objects[key]
	if r.Header.Get("If-None-Match") != "" && there {
		return false
	}
	match := r.Header.Get("If-Match")
	return match == "" || there && strings.Trim(match, `"`) == strings.Trim(ad70ETag(b), `"`)
}

// mt69Create sends an UNCHECKED CREATE with a mode and nothing else, and returns the status
// (RFC 1813 section 3.3.8).
func mt69Create(t *testing.T, conn net.Conn, dir []byte, name string) uint32 {
	t.Helper()
	r := mt69Call(t, conn, 501, 20, mt69NFS, 8, func(w *xdr.Writer) {
		w.Opaque(dir)
		w.String(name)
		// UNCHECKED, a mode, no uid, no gid, no size, and both times left alone.
		for _, v := range []uint32{0, 1, 0o644, 0, 0, 0, 0, 0} {
			w.Uint32(v)
		}
	})
	status := r.Uint32()
	if r.Err() != nil {
		t.Fatalf("the reply of CREATE of %q: %v", name, r.Err())
	}
	return status
}

// mt69Lookup asks for a name in a directory, and returns the status and the handle (RFC 1813
// section 3.3.3).
func mt69Lookup(t *testing.T, conn net.Conn, dir []byte, name string) (uint32, []byte) {
	t.Helper()
	r := mt69Call(t, conn, 501, 20, mt69NFS, 3, func(w *xdr.Writer) {
		w.Opaque(dir)
		w.String(name)
	})
	status := r.Uint32()
	if r.Err() != nil {
		t.Fatalf("the reply of LOOKUP of %q: %v", name, r.Err())
	}
	if status != 0 {
		return status, nil
	}
	handle := bytes.Clone(r.Opaque())
	if r.Err() != nil || len(handle) == 0 {
		t.Fatalf("the reply of LOOKUP of %q has a handle of %d bytes, and reading it gives %v", name, len(handle), r.Err())
	}
	return status, handle
}

// mt69Root connects to a run that serves, and returns the connection and the handle of the
// root directory.
func mt69Root(t *testing.T, run *mt69Run) (net.Conn, []byte) {
	t.Helper()
	conn := mt69Dial(t, run.address(t))
	status, handle := mt69MNT(t, conn, "/")
	if status != 0 {
		t.Fatalf("setup: %s: MNT of / has the status %d, want 0", run.what, status)
	}
	return conn, handle
}

// TestMt69StopWithACallInFlight: a call that runs when the stop begins gets its real answer,
// since the mount is closed only after the calls have ended.
//
// The store holds a GET that the call needs, and not a PUT. While a PUT is held, the change
// is made already. A mount that closes too early would still store it and answer, so the test
// would not notice. While a GET is held, the change is not made yet, and a mount that is
// closed then can only refuse it.
func TestMt69StopWithACallInFlight(t *testing.T) {
	const undrained = "shutdown did not drain within its bound"
	s3 := &mt69HoldS3{inner: &ad70S3{objects: map[string][]byte{}}, held: make(chan struct{}), released: make(chan struct{})}
	args := mt69S3(t, s3.ServeHTTP)
	args[1] = "s3://strata-test" // the bucket of ad70S3
	mt69Make(t, args[1], "", args[2:]...)

	// Three names of 60 bytes are more than the 96 bytes that the record of a directory
	// holds, so the next mount must fetch a block to look for a name.
	name := func(i int) string { return fmt.Sprintf("%060d", i) }
	run := mt69Start(t, args...)
	conn, root := mt69Root(t, run)
	for i := range 3 {
		if status := mt69Create(t, conn, root, name(i)); status != 0 {
			t.Fatalf("setup: CREATE of %q has the status %d, want 0", name(i), status)
		}
	}
	// The status alone does not show that there are three files: a CREATE that is taken for a
	// retransmission has the status 0 too.
	made := map[string]string{}
	for i := range 3 {
		status, handle := mt69Lookup(t, conn, root, name(i))
		if status != 0 {
			t.Fatalf("setup: LOOKUP of %q after its CREATE has the status %d, want 0", name(i), status)
		}
		if other, ok := made[string(handle)]; ok {
			t.Fatalf("setup: %q and %q have the same handle %x, want three files", other, name(i), handle)
		}
		made[string(handle)] = name(i)
	}
	conn.Close()
	run.stop(t)

	run = mt69Start(t, args...)
	conn, root = mt69Root(t, run)
	answered, stopped := make(chan struct{}), make(chan struct{})
	s3.hold()
	go func() {
		defer close(stopped)
		defer s3.release()
		defer run.cancel()
		select {
		case <-s3.held:
		case <-s3.released: // the test has failed already
			return
		case <-answered:
			t.Error("setup: CREATE was answered and no GET was held, so no call ran at the stop")
			return
		case <-time.After(flags49Bound):
			t.Errorf("setup: no GET was held within %v", flags49Bound)
			return
		}
		run.cancel()
		bound := time.After(flags49Bound)
		tick := time.NewTicker(5 * time.Millisecond)
		defer tick.Stop()
		for len(run.log.records(mt69Stopping)) == 0 {
			select {
			case <-tick.C:
			case <-bound:
				t.Errorf("%s has not logged %q within %v (%s)", run.what, mt69Stopping, flags49Bound, mt69StopRef)
				return
			}
		}
		// Time for a mount that closes too early to do so.
		time.Sleep(500 * time.Millisecond)
	}()
	// This runs before the cleanup of the run, which waits for its end.
	t.Cleanup(func() {
		s3.release()
		<-stopped
	})

	status := mt69Create(t, conn, root, name(3))
	early := false
	select {
	case <-s3.released:
	default:
		early = true
	}
	close(answered)
	conn.Close()
	<-stopped
	if status != 0 {
		t.Errorf("CREATE that ran when the stop began has the status %d, want 0, since the calls that run get up to 10 s before the mount is "+
			"closed (%s)", status, mt69StopRef)
	} else if early {
		t.Error("setup: CREATE was answered before the GET was released, so it did not wait for that GET")
	}
	run.wantClean(t, mt69StopRef)
	if n := len(run.log.records(undrained)); n != 0 {
		t.Errorf("%s logged %q %d times, want never (%s). Its events: %q", run.what, undrained, n, mt69StopRef, run.log.order())
	}

	run = mt69Start(t, args...)
	conn, root = mt69Root(t, run)
	if status, _ := mt69Lookup(t, conn, root, name(3)); status != 0 {
		t.Errorf("after the next start, LOOKUP of the name that CREATE made during the stop has the status %d, want 0 (%s)", status, mt69StopRef)
	}
	conn.Close()
	run.stop(t)
}

// TestMt69Forbidden is test 20: a store that refuses every request. What follows the error
// of the store is not pinned here.
func TestMt69Forbidden(t *testing.T) {
	args := mt69S3(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/xml")
		w.WriteHeader(http.StatusForbidden)
		io.WriteString(w, "<Error><Code>AccessDenied</Code><Message>Access Denied</Message></Error>")
	})
	run := mt69Start(t, args...)
	err := run.wantFailure(t, mt69TextRef)
	for _, part := range []string{"strata-config cannot be read", "HTTP 403"} {
		if !strings.Contains(err.Error(), part) {
			t.Errorf("%s: the error %q does not contain %q (%s)", run.what, err, part, mt69TextRef)
		}
	}
}

// mt69MainVar is the environment variable that makes the test program a child of
// TestMt69WholeRun. It holds the arguments of runMain as JSON.
const mt69MainVar = "STRATA_MT69_MAIN"

// mt69IfMain runs strata with the arguments that it was given and ends the process, if this
// is the child. 10 is added to the status, so that the parent can tell a return of runMain
// from the statuses 0, 1 and 2 of the test program itself.
func mt69IfMain(t *testing.T) {
	t.Helper()
	given := os.Getenv(mt69MainVar)
	if given == "" {
		return
	}
	var args []string
	if err := json.Unmarshal([]byte(given), &args); err != nil {
		t.Fatalf("setup: the arguments of the child: %v", err)
	}
	os.Exit(10 + runMain(args, os.Stdout, os.Stderr))
}

// TestMt69WholeRun is a mount as a user runs it: the whole command line, from the record
// "starting" to a clean stop at SIGTERM, in a process of its own. The second run shows that
// a filesystem that was stopped opens again. It has --allow-root and the first one has not,
// so the record about root squash shows that the flag gets from the command line to the mount.
func TestMt69WholeRun(t *testing.T) {
	mt69IfMain(t)
	executable, err := os.Executable()
	if err != nil {
		t.Fatalf("setup: os.Executable: %v", err)
	}
	dir := t.TempDir() + "/bucket"
	mt69Make(t, dir, "")
	const (
		squashOn  = `level=INFO msg="` + mt69SquashOn + `"`
		squashOff = `level=WARN msg="root squash is off (--allow-root)`
	)
	for _, tc := range []struct {
		name   string
		extra  []string
		squash string // the record about root squash, and the other one must not come
	}{
		{"first run", nil, squashOn},
		{"second run, --allow-root", []string{"--allow-root"}, squashOff},
	} {
		t.Run(tc.name, func(t *testing.T) {
			args := append([]string{"--bucket", dir, "--listen", "127.0.0.1:0"}, tc.extra...)
			given, err := json.Marshal(args)
			if err != nil {
				t.Fatalf("setup: the arguments of the child: %v", err)
			}
			log := &mt69Log{serving: make(chan struct{})}
			cmd := exec.Command(executable, "-test.run=^TestMt69WholeRun$")
			cmd.Env = append(os.Environ(), mt69MainVar+"="+string(given))
			cmd.Stderr = log
			cmd.WaitDelay = flags49Bound
			if err := cmd.Start(); err != nil {
				t.Fatalf("setup: starting the child: %v", err)
			}
			var ended error
			done := make(chan struct{})
			go func() {
				ended = cmd.Wait()
				close(done)
			}()
			t.Cleanup(func() {
				cmd.Process.Kill()
				select {
				case <-done:
				case <-time.After(2 * flags49Bound):
					t.Errorf("cleanup: the child has not ended %v after it was killed", 2*flags49Bound)
				}
			})

			select {
			case <-log.serving:
			case <-done:
				t.Fatalf("strata %q ended with %v and did not serve (%s). Its stderr:\n%s", args, ended, mt69StepsRef, log.text())
			case <-time.After(flags49Bound):
				t.Fatalf("strata %q has not printed that it serves within %v (%s). Its stderr:\n%s", args, flags49Bound, mt69StepsRef, log.text())
			}
			if err := cmd.Process.Signal(syscall.SIGTERM); err != nil {
				t.Fatalf("sending SIGTERM to the child: %v. Its stderr:\n%s", err, log.text())
			}
			select {
			case <-done:
			case <-time.After(flags49Bound):
				t.Fatalf("strata %q has not ended within %v after SIGTERM (%s). Its stderr:\n%s", args, flags49Bound, mt69StopRef, log.text())
			}
			var exit *exec.ExitError
			if !errors.As(ended, &exit) || exit.ExitCode() != 10 {
				t.Errorf("strata %q ended with %v after SIGTERM, want exit status 10, which is status 0 of runMain (%s). Its stderr:\n%s", args,
					ended, mt69StopRef, log.text())
			}

			// These records, once each and in this order. Others may stand between them.
			const (
				starting = "msg=starting "
				opened   = `msg="` + mt69Opened + `"`
				stopping = `msg="` + mt69Stopping + `"`
				clean    = `msg="` + mt69Clean + `"`
			)
			var found []string
			for _, line := range strings.Split(log.text(), "\n") {
				for _, record := range []string{starting, opened, squashOn, squashOff, stopping, clean} {
					if strings.Contains(line+" ", record) {
						found = append(found, record)
					}
				}
			}
			if want := []string{starting, opened, tc.squash, stopping, clean}; !slices.Equal(found, want) {
				t.Errorf("strata %q logged\n  %q\nwant\n  %q\n(%s; %s). Its stderr:\n%s", args, found, want, mt69StopRef, mt69SquashRef, log.text())
			}
		})
	}
}

// mt69ChildVar is the environment variable that makes the test program a child of
// TestMt69LogWithoutReader. It holds a mt69Child as JSON.
const mt69ChildVar = "STRATA_MT69_CHILD"

// mt69Child is what the child runs, and the file that it makes if runMount returned nil. An
// error goes to a file beside it, since the pipe can be broken.
type mt69Child struct {
	Args   []string
	Marker string
}

// mt69IfChild runs the mount and ends the process, if this is the child.
func mt69IfChild(t *testing.T) {
	t.Helper()
	given := os.Getenv(mt69ChildVar)
	if given == "" {
		return
	}
	var child mt69Child
	if err := json.Unmarshal([]byte(given), &child); err != nil {
		t.Fatalf("setup: the arguments of the child: %v", err)
	}
	plan := mt69Plan(t, child.Args...)
	if err := runMount(context.Background(), plan, os.Stderr, slog.New(slog.NewTextHandler(os.Stderr, nil))); err != nil {
		os.WriteFile(child.Marker+".error", []byte(err.Error()), 0o600)
		os.Exit(10)
	}
	if err := os.WriteFile(child.Marker, []byte("nil"), 0o600); err != nil {
		os.Exit(11)
	}
	os.Exit(0)
}

// TestMt69LogWithoutReader is test 21: the reader of standard error goes away while strata
// serves. Go ends a process that writes to a broken standard error, unless the process takes
// SIGPIPE, so without that rule a signal would end strata before its clean stop.
func TestMt69LogWithoutReader(t *testing.T) {
	mt69IfChild(t)
	executable, err := os.Executable()
	if err != nil {
		t.Fatalf("setup: os.Executable: %v", err)
	}
	base := t.TempDir()
	mt69Make(t, base+"/bucket", "")
	for _, sig := range []syscall.Signal{syscall.SIGINT, syscall.SIGTERM} {
		t.Run(sig.String(), func(t *testing.T) {
			marker := t.TempDir() + "/marker"
			given, err := json.Marshal(mt69Child{Args: []string{"--bucket", base + "/bucket", "--listen", "127.0.0.1:0"}, Marker: marker})
			if err != nil {
				t.Fatalf("setup: the arguments of the child: %v", err)
			}
			r, w, err := os.Pipe()
			if err != nil {
				t.Fatalf("setup: os.Pipe: %v", err)
			}
			t.Cleanup(func() { r.Close() })
			cmd := exec.Command(executable, "-test.run=^TestMt69LogWithoutReader$")
			cmd.Env = append(os.Environ(), mt69ChildVar+"="+string(given))
			cmd.Stderr = w
			err = cmd.Start()
			w.Close()
			if err != nil {
				t.Fatalf("setup: starting the child: %v", err)
			}
			var ended error
			done := make(chan struct{})
			go func() {
				ended = cmd.Wait()
				close(done)
			}()
			t.Cleanup(func() {
				cmd.Process.Kill()
				<-done
			})

			if err := r.SetReadDeadline(time.Now().Add(flags49Bound)); err != nil {
				t.Fatalf("setup: SetReadDeadline: %v", err)
			}
			said := ""
			for lines := bufio.NewReader(r); !strings.Contains(said, mt69ServingLine); {
				line, err := lines.ReadString('\n')
				said += line
				if err != nil && !strings.Contains(said, mt69ServingLine) {
					t.Fatalf("the child did not print that it serves within %v: %v. Its stderr:\n%s", flags49Bound, err, said)
				}
			}
			if err := r.Close(); err != nil {
				t.Fatalf("setup: closing the reading end: %v", err)
			}
			if err := cmd.Process.Signal(sig); err != nil {
				t.Errorf("sending %v to the child: %v; it can have ended by SIGPIPE already", sig, err)
			}
			select {
			case <-done:
			case <-time.After(flags49Bound):
				t.Fatalf("the child has not ended within %v after %v, so it is killed (%s)", flags49Bound, sig, mt69PipeRef)
			}
			_, missing := os.Stat(marker)
			if ended != nil || missing != nil {
				failure, _ := os.ReadFile(marker + ".error")
				t.Errorf("the child whose standard error has no reader ended with %v after %v, its marker gives %v, and the error of runMount "+
					"was %q. Want status 0 and a marker. A build that does not take SIGPIPE is ended by it, and leaves no marker (%s)",
					ended, sig, missing, failure, mt69PipeRef)
			}
		})
	}
}
