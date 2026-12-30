package volume_test

// The helpers of the tests of a writable Volume (ADR 0067 §8, §9). A mount holds a Volume
// beside what the tables of the ADR say that it keeps: its base, the ETag of that, and the
// highest epoch that it has used or read. Each check compares the two and moves the second.

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"strata/internal/fsinfo"
	"strata/internal/inode"
	"strata/internal/seal"
	"strata/internal/store"
	"strata/internal/volume"
)

// reqPut is the unconditional write of the flag.
const reqPut = `Put "fsinfo"`

// quarter is W/4 of a filesystem that v0.3 creates.
const quarter = 6 * time.Hour

const noFlagText = "this mount may not write fsinfo unconditionally"

// The messages of ADR 0067 §9 for a writable mount.
const (
	msgOurs      = "a write of fsinfo whose outcome was in doubt was stored"
	msgUnchanged = "fsinfo is still the one this mount holds, so the doubt is over; the next point uses the ETag just read"
	msgEarlier   = "an earlier write of fsinfo by this mount was stored late; the next point follows it"
	msgOlder     = "fsinfo is older than the one this mount holds; the mount stores nothing until a read shows something else"
	msgTheirs    = "another writer has written this bucket; copy what this mount has not stored before you stop it, and stop the other writer before you mount again"
	msgGone      = "fsinfo is gone; this mount stores nothing more"
	msgLevel     = "the level of the filesystem was raised; this mount stores nothing more"
	msgUndecided = "fsinfo is in doubt, and the read that would settle it decided nothing"
	msgNotRead   = "fsinfo could not be read again"
	msgFlag      = "the store lacks conditional writes; concurrent mounts are unsafe"
	msgNoFlag    = "the store does not support conditional writes, and this mount may not write fsinfo unconditionally"
)

// errRefused is an error of a write that no read gives. writeRefused gives it, and stores
// nothing.
var (
	errRefused   = errors.New("the fake store refuses the write")
	writeRefused = writeScript{landing: landsNever, err: errRefused}
)

// tap is the store of one mount. It keeps the body of each write that the mount sends.
type tap struct {
	*fakeStore

	lock   sync.Mutex
	bodies [][]byte
}

// newTap returns the store of a new mount. When the test ends, and before the log is
// judged, the writer and the attempts of all that was sent are forbidden in the log.
func (f *filesystem) newTap() *tap {
	s := &tap{fakeStore: f.store}
	f.t.Cleanup(func() {
		for _, body := range s.all() {
			payload, err := f.sealer.OpenFsinfo(body)
			if err != nil || len(payload) < offActive {
				f.t.Errorf("a write that was sent opens as %d bytes, %v, want a payload (ADR 0067 §8)", len(payload), err)
				continue
			}
			f.forbidIDs(payload)
		}
	})
	return s
}

func (s *tap) keepBody(body []byte) {
	s.lock.Lock()
	defer s.lock.Unlock()
	s.bodies = append(s.bodies, bytes.Clone(body))
}

// all gives the bodies so far, in order.
func (s *tap) all() [][]byte {
	s.lock.Lock()
	defer s.lock.Unlock()
	return slices.Clone(s.bodies)
}

func (s *tap) Put(ctx context.Context, key string, data []byte) error {
	s.keepBody(data)
	return s.fakeStore.Put(ctx, key, data)
}

func (s *tap) PutIfMatch(ctx context.Context, key string, data []byte, etag string) (string, error) {
	s.keepBody(data)
	return s.fakeStore.PutIfMatch(ctx, key, data, etag)
}

// mount is a writable Volume, and what it must hold.
type mount struct {
	*filesystem
	v     *volume.Volume
	sent  *tap
	allow bool

	// base is what Info must give, and etag what the next PutIfMatch must send. last is the
	// highest epoch that the mount has used or read.
	base *fsinfo.Info
	etag string
	last uint64
}

// mount opens the filesystem for writing. change can be nil.
func (f *filesystem) mount(change func(o *volume.Options)) *mount {
	f.t.Helper()
	m := &mount{filesystem: f, sent: f.newTap()}
	o := f.options(writable)
	o.Objects = m.sent
	if change != nil {
		change(&o)
	}
	m.allow = o.AllowUnconditional
	v, err := volume.Open(f.ctx, o)
	if o.Key != nil {
		if err := o.Key.Destroy(); err != nil {
			f.t.Errorf("Destroy of the key after Open: %v, want nil (ADR 0067 §12)", err)
		}
	}
	if err != nil || v == nil {
		f.t.Fatalf("Open of a sound filesystem gives a Volume: %v, and the error %v, want one and nil (ADR 0067 §7)", v != nil, err)
	}
	m.v = v
	m.follow(f.stored())
	m.wantBase("Open")
	f.wantLog("Open")
	f.store.begin()
	return m
}

// unconditional is the option of --allow-unconditional-root.
func unconditional(o *volume.Options) { o.AllowUnconditional = true }

// newMount is a mount of a new filesystem with an fsinfo of epoch 5.
func newMount(t *testing.T, encrypted bool, change func(o *volume.Options)) *mount {
	t.Helper()
	f := newFilesystem(t, encrypted)
	f.put(f.info(5))
	return f.mount(change)
}

// opened is what a sound object of fsinfo says.
func (f *filesystem) opened(object []byte) *fsinfo.Info {
	f.t.Helper()
	payload, err := f.sealer.OpenFsinfo(object)
	if err != nil {
		f.t.Fatalf("an fsinfo of this test does not open: %v (ADR 0067 §4)", err)
	}
	return f.decoded(payload)
}

// stored is the fsinfo that is there now, and its ETag.
func (f *filesystem) stored() (*fsinfo.Info, string) {
	f.t.Helper()
	object, etag, ok := f.store.object(fsinfoKey)
	if !ok {
		f.t.Fatal("this test has no fsinfo")
	}
	return f.opened(object), etag
}

// attempt is the body of the last write that was sent.
func (m *mount) attempt() []byte {
	m.t.Helper()
	bodies := m.sent.all()
	if len(bodies) == 0 {
		m.t.Fatal("this mount has sent no write")
	}
	return bodies[len(bodies)-1]
}

// mine is an fsinfo of this epoch with the writer of the mount and another attempt.
func (m *mount) mine(epoch uint64) *fsinfo.Info {
	m.t.Helper()
	i := m.info(epoch)
	i.Writer = m.opened(m.attempt()).Writer
	return i
}

// follow takes i as the base.
func (m *mount) follow(i *fsinfo.Info, etag string) {
	m.base, m.etag, m.last = i, etag, max(m.last, i.Epoch)
}

// putIf is the next conditional write.
func (m *mount) putIf() string {
	return fmt.Sprintf("PutIfMatch %q if %q", fsinfoKey, m.etag)
}

// reading is what a read of fsinfo gives. verdict is 0 if it decides nothing, and then
// fault says why.
type reading struct {
	what    string
	verdict fsinfo.Verdict
	set     func(m *mount)
	gone    bool
	level   bool
	quiet   bool // Ours after the Put of the flag, which is not logged
	fault   *fault
}

var (
	theAttempt = reading{what: "the attempt", verdict: fsinfo.Ours, set: func(m *mount) {
		m.store.set(fsinfoKey, m.attempt())
	}}
	theBase = reading{what: "the base", verdict: fsinfo.Unchanged, set: func(m *mount) {
		m.t.Helper()
		m.put(m.base)
	}}
	earlier = reading{what: "an earlier attempt", verdict: fsinfo.Earlier, set: func(m *mount) {
		m.t.Helper()
		m.put(m.mine(m.base.Epoch + 3))
	}}
	older = reading{what: "an older fsinfo", verdict: fsinfo.Older, set: func(m *mount) {
		m.t.Helper()
		m.put(m.info(m.base.Epoch - 1))
	}}
	theirs = reading{what: "a higher epoch of another writer", verdict: fsinfo.Theirs, set: func(m *mount) {
		m.t.Helper()
		m.put(m.info(m.base.Epoch + 1))
	}}
	noAnswer = reading{what: "a read without an answer", set: func(m *mount) {
		m.store.scriptRead(0, readScript{err: errFailed})
	}, fault: &fault{text: ": fsinfo cannot be read: the fake store answers 500", want: is(errFailed)}}
)

// ofLevelTwo is a reading of level 2 with added bytes. change can be nil.
func ofLevelTwo(what string, info func(m *mount) *fsinfo.Info, change func(payload []byte) []byte) reading {
	return reading{what: "level 2, " + what, verdict: fsinfo.Theirs, level: true, set: func(m *mount) {
		m.t.Helper()
		payload := m.encode(info(m))
		if change != nil {
			payload = change(payload)
		}
		m.putPayload(atLevel(payload, 2, 0xaa, 0xbb))
	}}
}

func higherEpoch(m *mount) *fsinfo.Info { return m.info(m.base.Epoch + 4) }

// readings are the rows of the first table of ADR 0067 §8 that a mount can meet.
func readings() []reading {
	all := []reading{
		theAttempt, theBase, earlier, older, theirs, noAnswer,
		{what: "an older fsinfo of the same writer", verdict: fsinfo.Older, set: func(m *mount) {
			m.t.Helper()
			m.put(m.mine(m.base.Epoch - 1))
		}},
		{what: "an equal epoch of another writer", verdict: fsinfo.Theirs, set: func(m *mount) {
			m.t.Helper()
			m.put(m.info(m.base.Epoch))
		}},
		{what: "no object", verdict: fsinfo.Theirs, gone: true, set: func(m *mount) { m.store.remove(fsinfoKey) }},
		ofLevelTwo("a higher epoch", higherEpoch, nil),
		ofLevelTwo("a lower epoch", func(m *mount) *fsinfo.Info { return m.info(m.base.Epoch - 1) }, nil),
		ofLevelTwo("the writer and the attempt of the base", func(m *mount) *fsinfo.Info { return m.base }, nil),
		ofLevelTwo("a rest that does not decode", higherEpoch, noWindow),
		ofLevelTwo("a newer active root", higherEpoch, func(p []byte) []byte { return newerRecord(p, offActive) }),
	}
	for _, x := range faults() {
		all = append(all, reading{what: x.what, fault: &x, set: func(m *mount) {
			m.t.Helper()
			x.set(m.filesystem, m.info(m.base.Epoch+1), 0)
		}})
	}
	return all
}

// readError is the error that a read must give: its whole text, and what it wraps.
type readError struct {
	text  string
	cause error
}

func (e *readError) Error() string { return e.text }
func (e *readError) Unwrap() error { return e.cause }

// readErrorOf is the error that Open gives for a fault (ADR 0067 §7), once its set has
// run.
func (f *filesystem) readErrorOf(x *fault) error {
	f.t.Helper()
	var cause error
	if object, _, ok := f.store.object(fsinfoKey); ok {
		var payload []byte
		if payload, cause = f.sealer.OpenFsinfo(object); cause == nil {
			_, cause = fsinfo.Decode(payload)
		}
	}
	for _, c := range []error{cause, nil, errFailed} {
		if x.want.ok(c) {
			return &readError{f.wantText(*x), c}
		}
	}
	f.t.Fatalf("%s: this test does not know the error of the read", x.what)
	return nil
}

// canceledRead is the error of a read whose context has ended.
func canceledRead() error {
	return &readError{theName + ": fsinfo cannot be read: context canceled", context.Canceled}
}

// expected is what a read makes of a Volume: what Settle returns, and the lines.
type expected struct {
	one    error // ErrInDoubt, ErrDiverged or nil
	beside []error
	lines  []record
}

// judge gives what follows from a reading that is in the store, and moves the mount as the
// last table of ADR 0067 §8 says. known says that the read was an idle one in Known.
func (m *mount) judge(r reading, known bool) expected {
	m.t.Helper()
	ours := number(m.base.Epoch)
	switch {
	case r.fault != nil:
		err := m.readErrorOf(r.fault)
		if known {
			return expected{nil, []error{err}, []record{line(slog.LevelWarn, msgNotRead, "our_epoch", ours, "err", err.Error())}}
		}
		return expected{volume.ErrInDoubt, []error{err}, []record{line(slog.LevelError, msgUndecided, "our_epoch", ours, "err", err.Error())}}
	case r.gone:
		return expected{volume.ErrDiverged, nil, []record{line(slog.LevelError, msgGone, "our_epoch", ours)}}
	case r.level:
		return expected{volume.ErrDiverged, []error{&fsinfo.LevelError{Level: 2}},
			[]record{line(slog.LevelError, msgLevel, "our_epoch", ours, "err", levelTwoRefusal)}}
	}

	got, etag := m.stored()
	their := number(got.Epoch)
	var e expected
	switch r.verdict {
	case fsinfo.Ours:
		if !r.quiet {
			e.lines = []record{line(slog.LevelInfo, msgOurs, "epoch", their)}
		}
		m.follow(got, etag)
	case fsinfo.Unchanged:
		if !known {
			e.lines = []record{line(slog.LevelWarn, msgUnchanged, "our_epoch", ours, "held_etag", m.etag, "etag", etag)}
		}
		m.etag = etag
	case fsinfo.Earlier:
		e.lines = []record{line(slog.LevelWarn, msgEarlier, "our_epoch", ours, "their_epoch", their)}
		m.follow(got, etag)
	case fsinfo.Older:
		e.one, e.beside = volume.ErrInDoubt, []error{volume.ErrOlder}
		e.lines = []record{line(slog.LevelError, msgOlder, "our_epoch", ours, "their_epoch", their, "writer", got.Label)}
	case fsinfo.Theirs:
		e.one = volume.ErrDiverged
		e.lines = []record{line(slog.LevelError, msgTheirs, "our_epoch", ours, "their_epoch", their, "writer", got.Label)}
	default:
		m.t.Fatalf("this test has no verdict for %q", r.what)
	}
	return e
}

// theFive are the errors of which an error of Swap matches exactly one (ADR 0067 §8).
var theFive = []error{volume.ErrNotStored, volume.ErrInDoubt, volume.ErrDiverged, volume.ErrNoEpoch, volume.ErrInvalid}

// theOthers are what can stand beside one of the five, and must not without a cause.
var theOthers = []error{
	volume.ErrOlder,
	store.ErrPrecondition, store.ErrUnsupported, store.ErrNotFound,
	errReplyLost, errRefused, errFailed, err404, err409, err412, err501,
	context.Canceled,
	seal.ErrCorrupt, seal.ErrNewer, seal.ErrOtherConfig, fsinfo.ErrDamaged, inode.ErrDamaged,
}

// holds says whether err is, or wraps, an error of exactly this text.
func holds(err error, text string) bool {
	if err == nil {
		return false
	}
	if err.Error() == text {
		return true
	}
	switch e := err.(type) {
	case interface{ Unwrap() error }:
		return holds(e.Unwrap(), text)
	case interface{ Unwrap() []error }:
		return slices.ContainsFunc(e.Unwrap(), func(x error) bool { return holds(x, text) })
	}
	return false
}

// wantOne checks an error: it matches one of the five and no other, and beside it stands
// all of beside and nothing else. Without one, it matches none of the five. Without both,
// it must be nil.
func (m *mount) wantOne(what string, err, one error, beside ...error) {
	m.t.Helper()
	all := errors.Join(beside...)
	if one == nil && all == nil {
		if err != nil {
			m.t.Errorf("%s = %v, want nil (ADR 0067 §8, §9)", what, err)
		}
		return
	}
	if err == nil {
		m.t.Errorf("%s = nil, want %v beside %v (ADR 0067 §8, §9)", what, one, beside)
		return
	}
	for _, target := range theFive {
		if got, want := errors.Is(err, target), target == one; got != want {
			m.t.Errorf("%s = %v, which matches %q: %v, want %v (ADR 0067 §8)", what, err, target, got, want)
		}
	}
	for _, target := range theOthers {
		if got, want := errors.Is(err, target), errors.Is(all, target); got != want {
			m.t.Errorf("%s = %v, which matches %q beside it: %v, want %v (ADR 0067 §8)", what, err, target, got, want)
		}
	}
	var got, want *fsinfo.LevelError
	isLevel, wantLevel := errors.As(err, &got), errors.As(all, &want)
	if isLevel != wantLevel || isLevel && *got != *want {
		m.t.Errorf("%s = %v, which has the LevelError %v, want %v (ADR 0067 §8)", what, err, got, want)
	}
	var reserved *fsinfo.ReservedError
	if errors.As(err, &reserved) {
		m.t.Errorf("%s = %v, which holds a *fsinfo.ReservedError, want that only from Open (ADR 0067 §7, §12)", what, err)
	}
	for _, b := range beside {
		if !holds(err, b.Error()) {
			m.t.Errorf("%s = %v, which does not wrap the error %q (ADR 0067 §8)", what, err, b)
		}
	}
}

// wantBase checks Info.
func (m *mount) wantBase(what string) {
	m.t.Helper()
	m.wantInfo(what, m.v.Info(), m.base)
}

// linesOf are the lines for the replies of the writes of one Swap.
func (m *mount) linesOf(writes []error) []record {
	switch {
	case !slices.Contains(writes, err501):
		return nil
	case m.allow:
		return []record{line(slog.LevelWarn, msgFlag)}
	}
	return []record{line(slog.LevelError, msgNoFlag, "our_epoch", number(m.base.Epoch))}
}

// wantSwap calls Swap, which must send these requests, the last of which is a read that
// gives r. writes are the errors that its writes give. It returns what Settle would.
func (m *mount) wantSwap(what string, r reading, writes []error, requests ...string) expected {
	m.t.Helper()
	lines, before := m.linesOf(writes), len(m.sent.all())
	m.store.begin()
	err := m.v.Swap(m.ctx, activeRoot(0x55), 2)
	if len(m.sent.all()) > before {
		epoch := m.opened(m.attempt()).Epoch
		if epoch != m.last+1 {
			m.t.Errorf("%s: the attempt has epoch %d, want %d, one above all that the mount used or read (ADR 0067 §8)", what, epoch, m.last+1)
		}
		m.last = max(m.last, epoch)
	}
	e := m.judge(r, false)
	one, beside := e.one, slices.Clone(e.beside)
	if r.verdict == fsinfo.Unchanged || r.verdict == fsinfo.Earlier {
		one = volume.ErrNotStored
	}
	if one == volume.ErrNotStored || one == volume.ErrInDoubt {
		beside = append(beside, writes...)
		if err != nil && !m.allow && slices.Contains(writes, err501) && !strings.Contains(err.Error(), noFlagText) {
			m.t.Errorf("%s: Swap = %q, want a text with %q (ADR 0067 §8)", what, err, noFlagText)
		}
	}
	m.wantOne(what+": Swap", err, one, beside...)
	m.wantRequests(what+": Swap", requests...)
	m.wantBase(what + ": after Swap")
	m.wantLog(what+": Swap", append(lines, e.lines...)...)
	return e
}

// wantStored calls Swap, which must store its point with one write.
func (m *mount) wantStored(what string) {
	m.t.Helper()
	m.wantStoredAfter(what, nil)
}

// wantStoredAfter is wantStored for a Swap that sends other requests first, and logs these
// lines for them.
func (m *mount) wantStoredAfter(what string, lines []record, first ...string) {
	m.t.Helper()
	requests := append(slices.Clone(first), m.putIf())
	root := activeRoot(byte(m.last + 1))
	m.store.begin()
	err := m.v.Swap(m.ctx, root, 1)
	m.wantOne(what+": Swap", err, nil)
	m.wantRequests(what+": Swap", requests...)

	got, etag := m.stored()
	var p fsinfo.Point
	p.LastEpoch = m.last
	p.Time = m.clock.Now().UnixNano()
	p.Change = 1
	p.Writer = got.Writer
	p.Attempt = got.Attempt
	p.Label = "host/1"
	p.Active = root
	want, err := m.base.Next(p)
	if err != nil {
		m.t.Fatalf("%s: Next for what is stored = %v, want an Info (ADR 0067 §8)", what, err)
	}
	m.wantInfo(what+": what is stored", got, want)
	m.follow(got, etag)
	m.wantBase(what + ": after Swap")
	m.wantLog(what+": Swap", lines...)
}

// wantSettle calls Settle, which must read once, and find r.
func (m *mount) wantSettle(what string, r reading) {
	m.t.Helper()
	m.store.begin()
	err := m.v.Settle(m.ctx)
	e := m.judge(r, false)
	m.wantOne(what+": Settle", err, e.one, e.beside...)
	m.wantRequests(what+": Settle", reqFsinfo)
	m.wantBase(what + ": after Settle")
	m.wantLog(what+": Settle", e.lines...)
}

// wantNothingToSettle calls Settle without a doubt.
func (m *mount) wantNothingToSettle(what string) {
	m.t.Helper()
	m.store.begin()
	m.wantOne(what+": Settle without a doubt", m.v.Settle(m.ctx), nil)
	m.wantRequests(what + ": Settle without a doubt")
	m.wantLog(what + ": Settle without a doubt")
}

// wantDiverged checks that each call returns the error of the divergence and sends no
// request, also when the bucket shows the base again.
func (m *mount) wantDiverged(what string, beside ...error) {
	m.t.Helper()
	what += ", once diverged"
	for range 2 {
		m.store.begin()
		m.wantOne(what+": Settle", m.v.Settle(m.ctx), volume.ErrDiverged, beside...)
		m.wantOne(what+": Swap", m.v.Swap(m.ctx, activeRoot(0x66), 3), volume.ErrDiverged, beside...)
		moved, err := m.v.Refresh(m.ctx)
		if moved {
			m.t.Errorf("%s: Refresh = true, want false (ADR 0067 §8, §9)", what)
		}
		m.wantOne(what+": Refresh", err, volume.ErrDiverged, beside...)
		m.wantRequests(what)
		m.wantBase(what)
		m.wantLog(what)

		m.put(m.base)
		m.clock.move(4 * quarter)
		what += ", and the base is there again"
	}
}

// wantAfter checks what follows a Swap that gave e for r and whose attempt was sent: a
// divergence stays, a doubt stays until a read shows the attempt, and the next Swap uses
// the right ETag and epoch.
func (m *mount) wantAfter(what string, r reading, e expected) {
	m.t.Helper()
	switch e.one {
	case volume.ErrDiverged:
		m.wantDiverged(what, e.beside...)
		return
	case volume.ErrInDoubt:
		r.set(m)
		m.wantSettle(what+", and the same again", r)
		theAttempt.set(m)
		m.wantSettle(what+", and then the attempt", theAttempt)
	}
	m.wantNothingToSettle(what)
	m.wantStored(what + ", and the next point")
}

// doubt brings the mount in doubt. Its attempt is open, and was not stored.
func (m *mount) doubt() {
	m.t.Helper()
	m.store.scriptWrites(writeRefused)
	noAnswer.set(m)
	m.wantSwap("a doubt", noAnswer, []error{errRefused}, m.putIf(), reqFsinfo)
}

// reply is what a write gives.
type reply struct {
	what   string
	script writeScript
	errs   []error
}

// replies are those of PutIfMatch that leave a mount in doubt.
func replies() []reply {
	return []reply{
		{"no ETag", writeNoETag, nil},
		{"412", write412, []error{err412}},
		{"409", write409, []error{err409}},
		{"404", write404, []error{err404}},
		{"501", write501, []error{err501}},
		{"501, and stored", write501Stored, []error{err501}},
		{"a lost reply", writeLost, []error{errReplyLost}},
		{"an error, and not stored", writeRefused, []error{errRefused}},
	}
}

// wantReplyAndReading checks a Swap whose PutIfMatch gives this reply and whose read gives
// r, and what follows it.
func wantReplyAndReading(t *testing.T, encrypted bool, change func(o *volume.Options), w reply, r reading) {
	t.Helper()
	what := "a write with " + w.what + ", then " + r.what
	m := newMount(t, encrypted, change)
	m.store.scriptWrites(w.script)
	m.store.hooks(nil, func(n int, _ request) {
		if n == 0 {
			r.set(m)
		}
	})
	e := m.wantSwap(what, r, w.errs, m.putIf(), reqFsinfo)
	m.store.hooks(nil, nil)
	m.wantAfter(what, r, e)
}

// wantRefresh calls Refresh, which must read once, and find r.
func (m *mount) wantRefresh(what string, r reading, known bool) expected {
	m.t.Helper()
	m.store.begin()
	moved, err := m.v.Refresh(m.ctx)
	e := m.judge(r, known)
	if want := r.verdict == fsinfo.Ours || r.verdict == fsinfo.Earlier; moved != want {
		m.t.Errorf("%s: Refresh = %v, %v, want %v (ADR 0067 §9)", what, moved, err, want)
	}
	m.wantOne(what+": Refresh", err, e.one, e.beside...)
	m.wantRequests(what+": Refresh", reqFsinfo)
	m.wantBase(what + ": after Refresh")
	m.wantLog(what+": Refresh", e.lines...)
	return e
}

// wantNotDue calls Refresh, which must send no request.
func (m *mount) wantNotDue(what string) {
	m.t.Helper()
	m.store.begin()
	if moved, err := m.v.Refresh(m.ctx); moved || err != nil {
		m.t.Errorf("%s: Refresh = %v, %v, want false, nil (ADR 0067 §9)", what, moved, err)
	}
	m.wantRequests(what + ": Refresh before a read is due")
	m.wantBase(what)
	m.wantLog(what)
}
