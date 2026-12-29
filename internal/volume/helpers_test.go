package volume_test

// Tests of internal/volume, written from ADR 0067 without the implementation. This file
// has the helpers that all of them use: a filesystem in the fake store, payloads of
// fsinfo, the log, and the checks of an error.
//
// The clean-up of each filesystem checks that no record of its log holds the key, the id
// of the filesystem, a writer or an attempt (ADR 0067 §9).

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"strata/internal/block"
	"strata/internal/fsinfo"
	"strata/internal/inode"
	"strata/internal/policy"
	"strata/internal/seal"
	"strata/internal/store"
	"strata/internal/tree"
	"strata/internal/volume"
)

// theName is B of ADR 0067 §7, unless a test sets another name.
const theName = "s3://volume-test"

const (
	configKey = "strata-config"
	fsinfoKey = "fsinfo"
	rootKey   = "root"
)

// maxChunk is the max-chunk of every filesystem here.
const maxChunk uint32 = 1 << 20

// The offsets of ADR 0067 §4 that a test changes. The version of a record is in the
// upper 4 bits of its byte 60 (§3).
const (
	offWindow   = 28
	offReserved = 35
	offWriter   = 36
	offAttempt  = 52
	offActive   = 132
	offRoots    = 644
	rootRecord  = 16
	recType     = 8
	recVersion  = 60
)

// The requests of ADR 0067 §7, with their limits.
const (
	reqConfig     = `Get "strata-config", limit 1024`
	reqRoot       = `Head "root"`
	reqFsinfo     = `GetWithETag "fsinfo", limit 65536`
	reqHeadFsinfo = `Head "fsinfo"`
	reqListData   = `List "b/" after "", at most 1`
	reqListMeta   = `List "m/" after "", at most 1`
	reqListAll    = `List "" after "", at most 18`
)

const formatFour = "it says bucket format 4, and this build reads only format 3; nothing in it is verified yet, so it may also have been altered"

const newerActiveText = "the record of the inode file has version 1, which this release of strata does not know"

const levelTwoRefusal = "the filesystem has level 2, and this release of strata knows levels up to 1; use a release that knows level 2, or mount with --read-only"

const levelTwoWarning = "the filesystem has level 2, and this release of strata knows levels up to 1; some data may be unreadable with this release, and gives an I/O error; a release that knows level 2 can read all of it"

const levelThreeWarning = "the filesystem has level 3, and this release of strata knows levels up to 1; some data may be unreadable with this release, and gives an I/O error; a release that knows level 3 can read all of it"

const snapshotsText = "the filesystem has snapshots, which this release of strata does not show"

// mode is a kind of mount. A wrapped one gives Open a store.ReadOnly over the store.
type mode struct {
	name     string
	readOnly bool
	wrapped  bool
}

var (
	writable     = mode{name: "writable"}
	readOnly     = mode{name: "read-only", readOnly: true}
	readOnlyOver = mode{name: "read-only over a store.ReadOnly", readOnly: true, wrapped: true}
)

var (
	allModes     = []mode{writable, readOnly, readOnlyOver}
	readingModes = []mode{readOnly, readOnlyOver}
)

// each runs a test for a plain and an encrypted filesystem, in each of these modes.
func each(t *testing.T, modes []mode, run func(t *testing.T, encrypted bool, m mode)) {
	t.Helper()
	for _, encrypted := range []bool{false, true} {
		protection := "plain"
		if encrypted {
			protection = "encrypted"
		}
		for _, m := range modes {
			t.Run(protection+", "+m.name, func(t *testing.T) { run(t, encrypted, m) })
		}
	}
}

// clock is the clock of a mount. It stands still until the test moves it.
type clock struct {
	mu  sync.Mutex
	now time.Time
}

func newClock() *clock {
	return &clock{now: time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)}
}

func (c *clock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

// move adds d, which can be negative.
func (c *clock) move(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

// record is a line of the log. fields has the text of each value.
type record struct {
	level   slog.Level
	message string
	fields  map[string]string
}

// line is a record that a test expects. fields are the keys and the values in turn. The
// value of err is what wantKept puts there: the whole text of the returned error.
func line(level slog.Level, message string, fields ...string) record {
	r := record{level: level, message: message, fields: make(map[string]string)}
	for i := 0; i+1 < len(fields); i += 2 {
		r.fields[fields[i]] = fields[i+1]
	}
	return r
}

// secret is a byte string that no record may hold.
type secret struct {
	what  string
	bytes []byte
}

// keeper keeps every record of a log.
type keeper struct {
	mu      sync.Mutex
	records []record
	taken   int
	secrets []secret
}

// newKeeper returns a log that looks for the secrets when the test ends.
func newKeeper(t *testing.T) *keeper {
	k := new(keeper)
	t.Cleanup(func() {
		k.mu.Lock()
		defer k.mu.Unlock()
		for _, r := range k.records {
			text := fmt.Sprintf("%s %v", r.message, r.fields)
			for _, s := range k.secrets {
				if form := shown(text, s.bytes); form != "" {
					t.Errorf("the record %q holds %s as %q, want no such record (ADR 0067 §9)", text, s.what, form)
				}
			}
		}
	})
	return k
}

// shown returns the form in which text holds b, or the first 8 bytes of it, or "".
func shown(text string, b []byte) string {
	start := b[:min(8, len(b))]
	lower := hex.EncodeToString(start)
	for _, form := range []string{string(start), lower, strings.ToUpper(lower), strings.Trim(fmt.Sprint(start), "[]")} {
		if strings.Contains(text, form) {
			return form
		}
	}
	return ""
}

func (k *keeper) forbid(what string, b []byte) {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.secrets = append(k.secrets, secret{what, bytes.Clone(b)})
}

// take returns the records since the last call.
func (k *keeper) take() []record {
	k.mu.Lock()
	defer k.mu.Unlock()
	records := slices.Clone(k.records[k.taken:])
	k.taken = len(k.records)
	return records
}

// handler is the slog.Handler of a keeper.
type handler struct {
	k      *keeper
	prefix string
	fields map[string]string
}

func (h handler) Enabled(context.Context, slog.Level) bool { return true }

func (h handler) with(attrs []slog.Attr) map[string]string {
	fields := make(map[string]string)
	for key, value := range h.fields {
		fields[key] = value
	}
	for _, a := range attrs {
		fields[h.prefix+a.Key] = a.Value.Resolve().String()
	}
	return fields
}

func (h handler) WithAttrs(attrs []slog.Attr) slog.Handler {
	h.fields = h.with(attrs)
	return h
}

func (h handler) WithGroup(name string) slog.Handler {
	h.prefix += name + "."
	return h
}

func (h handler) Handle(_ context.Context, r slog.Record) error {
	var attrs []slog.Attr
	r.Attrs(func(a slog.Attr) bool {
		attrs = append(attrs, a)
		return true
	})
	h.k.mu.Lock()
	defer h.k.mu.Unlock()
	h.k.records = append(h.k.records, record{level: r.Level, message: r.Message, fields: h.with(attrs)})
	return nil
}

// marker is the key of a value in the context that a test gives. Each request must have
// that context, or one made from it.
type marker struct{}

// filesystem is a filesystem in a fake store. A new one has its strata-config, and no
// fsinfo.
type filesystem struct {
	t      *testing.T
	ctx    context.Context
	store  *fakeStore
	sealer seal.Sealer
	log    *keeper
	clock  *clock

	// key is nil in a plain filesystem.
	key []byte
}

func newFilesystem(t *testing.T, encrypted bool) *filesystem {
	t.Helper()
	f := &filesystem{t: t, store: newFakeStore(t, theName), log: newKeeper(t), clock: newClock()}
	f.ctx = context.WithValue(context.Background(), marker{}, true)
	var object []byte
	var err error
	if encrypted {
		f.key = randomKey(t)
		f.log.forbid("the key", f.key)
		object, err = seal.NewKeyedConfig(maxChunk, seal.CompressionNone, newKey(t, f.key))
	} else {
		object, err = seal.NewPlainConfig(maxChunk, seal.CompressionNone)
	}
	if err != nil {
		t.Fatalf("a strata-config for this test: %v, want an object (ADR 0062 §6)", err)
	}
	if encrypted {
		f.sealer, err = seal.UnlockKeyed(object, newKey(t, f.key))
	} else {
		f.sealer, err = seal.UnlockPlain(object)
	}
	if err != nil {
		t.Fatalf("the strata-config of this test does not open: %v (ADR 0062 §10)", err)
	}
	id := f.sealer.Config().ID
	f.log.forbid("the id of the filesystem", id[:])
	f.store.set(configKey, object)
	return f
}

func randomKey(t *testing.T) []byte {
	t.Helper()
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		t.Fatalf("32 random bytes: %v", err)
	}
	return b
}

func newKey(t *testing.T, b []byte) *seal.Key {
	t.Helper()
	key, err := seal.NewKey(b)
	if err != nil {
		t.Fatalf("NewKey of 32 bytes: %v, want a key (ADR 0062 §13)", err)
	}
	return key
}

// options are those of a mount that fits the filesystem.
func (f *filesystem) options(m mode) volume.Options {
	f.t.Helper()
	var o volume.Options
	o.Objects = f.store
	if m.wrapped {
		o.Objects = store.ReadOnly{Store: f.store}
	}
	if f.key != nil {
		o.Encrypted = true
		o.Key = newKey(f.t, f.key)
	}
	o.ReadOnly = m.readOnly
	o.Label = "host/1"
	o.Log = slog.New(handler{k: f.log})
	o.Now = f.clock.Now
	return o
}

// open calls Open, and then destroys the key as cmd/strata does.
func (f *filesystem) open(ctx context.Context, m mode) (*volume.Volume, error) {
	f.t.Helper()
	o := f.options(m)
	v, err := volume.Open(ctx, o)
	if o.Key != nil {
		if err := o.Key.Destroy(); err != nil {
			f.t.Errorf("Destroy of the key after Open: %v, want nil, since the caller destroys it (ADR 0067 §12)", err)
		}
	}
	return v, err
}

// mustOpen opens a sound filesystem. It leaves the requests and the log as they are.
func (f *filesystem) mustOpen(m mode) *volume.Volume {
	f.t.Helper()
	v, err := f.open(f.ctx, m)
	if err != nil || v == nil {
		f.t.Fatalf("Open of a sound filesystem gives a Volume: %v, and the error %v, want one and nil (ADR 0067 §7)", v != nil, err)
	}
	return v
}

// activeRoot is a sound inode file of one block, which nobody stored.
func activeRoot(first byte) inode.FileRecord {
	var r inode.FileRecord
	r.Tree.Size = 65_536
	r.Tree.Used = 65_536
	r.Tree.Name = seal.Name{0: first, 31: 1}
	r.Inodes = 1
	return r
}

// point is what a mount gives to First and Next, with a new writer and a new attempt.
func point(epoch uint64) fsinfo.Point {
	var p fsinfo.Point
	p.LastEpoch = epoch - 1
	p.Time = 1000 * int64(epoch)
	p.Change = 1
	p.Writer = fsinfo.NewID()
	p.Attempt = fsinfo.NewID()
	p.Label = fmt.Sprintf("writer/%d", epoch)
	p.Active = activeRoot(byte(epoch))
	return p
}

// info is a sound Info of this epoch, without a retained root.
func (f *filesystem) info(epoch uint64) *fsinfo.Info {
	f.t.Helper()
	i, err := fsinfo.First(point(epoch))
	if err != nil {
		f.t.Fatalf("First = %v, want an Info (ADR 0067 §12)", err)
	}
	i.Epoch = epoch
	return i
}

// next is the Info that follows base, with an epoch above that of base.
func (f *filesystem) next(base *fsinfo.Info, epoch uint64) *fsinfo.Info {
	f.t.Helper()
	i, err := base.Next(point(epoch))
	if err != nil || i.Epoch != epoch {
		f.t.Fatalf("Next for epoch %d = %+v, %v, want an Info of that epoch (ADR 0067 §8)", epoch, i, err)
	}
	return i
}

func (f *filesystem) encode(i *fsinfo.Info) []byte {
	f.t.Helper()
	payload, err := i.Encode()
	if err != nil {
		f.t.Fatalf("Encode of an Info of this test = %v, want a payload (ADR 0067 §12)", err)
	}
	return payload
}

// atLevel gives a payload another level, and bytes after the last retained root (ADR
// 0067 §13).
func atLevel(payload []byte, level uint32, extra ...byte) []byte {
	p := append(bytes.Clone(payload), extra...)
	p[0], p[1], p[2], p[3] = byte(level>>24), byte(level>>16), byte(level>>8), byte(level)
	return p
}

// newerRecord gives the record at off the version 1.
func newerRecord(payload []byte, off int) []byte {
	p := bytes.Clone(payload)
	p[off+recVersion] = p[off+recVersion]&0x0f | 0x10
	return p
}

// noWindow gives a payload a window of 0, which is damage at every level.
func noWindow(payload []byte) []byte {
	p := bytes.Clone(payload)
	clear(p[offWindow : offWindow+4])
	return p
}

// forbidIDs forbids the writer and the attempt of a payload in the log.
func (f *filesystem) forbidIDs(payload []byte) {
	f.log.forbid("a writer", payload[offWriter:offWriter+16])
	f.log.forbid("an attempt", payload[offAttempt:offAttempt+16])
}

// seal seals a payload, and forbids its writer and its attempt in the log.
func (f *filesystem) seal(payload []byte) []byte {
	f.t.Helper()
	f.forbidIDs(payload)
	object, err := f.sealer.SealFsinfo(payload)
	if err != nil {
		f.t.Fatalf("SealFsinfo of %d bytes: %v, want an object (ADR 0062 §5)", len(payload), err)
	}
	return object
}

// putPayload stores an fsinfo of this payload.
func (f *filesystem) putPayload(payload []byte) {
	f.t.Helper()
	f.store.set(fsinfoKey, f.seal(payload))
}

// put stores an fsinfo of i, and returns its payload.
func (f *filesystem) put(i *fsinfo.Info) []byte {
	f.t.Helper()
	payload := f.encode(i)
	f.putPayload(payload)
	return payload
}

// decoded is what a payload says.
func (f *filesystem) decoded(payload []byte) *fsinfo.Info {
	f.t.Helper()
	i, err := fsinfo.Decode(payload)
	if err != nil {
		f.t.Fatalf("Decode of a payload of this test = %v, want an Info (ADR 0067 §4)", err)
	}
	return i
}

func cloneInfo(i *fsinfo.Info) *fsinfo.Info {
	c := *i
	c.Retained = slices.Clone(i.Retained)
	return &c
}

// wantInfo checks that two Infos say the same. A nil and an empty Retained do.
func (f *filesystem) wantInfo(what string, got, want *fsinfo.Info) {
	f.t.Helper()
	if got == nil {
		f.t.Errorf("%s: Info is nil, want %+v (ADR 0067 §12)", what, want)
		return
	}
	g, w := *got, *want
	if len(g.Retained) == 0 && len(w.Retained) == 0 {
		g.Retained, w.Retained = nil, nil
	}
	if !reflect.DeepEqual(g, w) {
		f.t.Errorf("%s: Info is\n%+v, want\n%+v (ADR 0067 §9, §12)", what, g, w)
	}
}

// check is what an error must match.
type check struct {
	what string
	ok   func(err error) bool
}

func is(targets ...error) check {
	return check{fmt.Sprintf("an error that matches each of %q", targets), func(err error) bool {
		for _, target := range targets {
			if !errors.Is(err, target) {
				return false
			}
		}
		return true
	}}
}

func asFormat(format uint64) check {
	return check{fmt.Sprintf("a *seal.UnknownFormatError of format %d", format), func(err error) bool {
		var e *seal.UnknownFormatError
		return errors.As(err, &e) && e.Format == format
	}}
}

func asLevel(level uint32) check {
	return check{fmt.Sprintf("a *fsinfo.LevelError of level %d", level), func(err error) bool {
		var e *fsinfo.LevelError
		return errors.As(err, &e) && e.Level == level
	}}
}

// asNewer is the error for the inode file's own record of version 1. It is no damage
// (ADR 0067 §3).
func asNewer() check {
	return check{"the *inode.VersionError of version 1 of the inode file's own record, and no damage", func(err error) bool {
		var e *inode.VersionError
		return errors.As(err, &e) && *e == inode.VersionError{File: true, Version: 1} && errors.Is(err, seal.ErrNewer) &&
			!errors.Is(err, fsinfo.ErrDamaged) && !errors.Is(err, inode.ErrDamaged) && !errors.Is(err, seal.ErrCorrupt)
	}}
}

// asNone is "none" of the third column of ADR 0067 §7: no value or type that a package
// of strata exports.
func asNone() check {
	return check{"no error value or type that a package of strata exports", func(err error) bool {
		for _, target := range []error{
			store.ErrNotFound, store.ErrPrecondition, store.ErrUnsupported, store.ErrForbidden,
			seal.ErrCorrupt, seal.ErrNewer, seal.ErrOtherConfig, seal.ErrConfigDamaged, seal.ErrNoKey, seal.ErrKeySpent,
			policy.ErrKeyMissing, policy.ErrKeyNotUsed, policy.ErrKeyMismatch,
			fsinfo.ErrDamaged, fsinfo.ErrInvalid, inode.ErrDamaged, inode.ErrInvalid, tree.ErrMalformed, block.ErrMissing,
			volume.ErrInvalid, volume.ErrOlder, volume.ErrLost,
			volume.ErrNotStored, volume.ErrInDoubt, volume.ErrDiverged, volume.ErrNoEpoch,
			volume.ErrConfigStored, volume.ErrConfigTaken,
			block.ErrDamaged, block.ErrChanged, block.ErrClosed,
		} {
			if errors.Is(err, target) {
				return false
			}
		}
		var tooLarge *store.TooLargeError
		var format *seal.UnknownFormatError
		var level *fsinfo.LevelError
		var damaged *inode.RecordError
		var newer *inode.VersionError
		var reserved *fsinfo.ReservedError
		return !errors.As(err, &tooLarge) && !errors.As(err, &format) && !errors.As(err, &level) && !errors.As(err, &damaged) &&
			!errors.As(err, &newer) && !errors.As(err, &reserved)
	}}
}

// wantError checks an error. An empty text is not compared.
func (f *filesystem) wantError(what string, err error, text string, want check) {
	f.t.Helper()
	if err == nil {
		f.t.Errorf("%s: the error is nil, want %s (ADR 0067 §7, §9)", what, want.what)
		return
	}
	if text != "" && err.Error() != text {
		f.t.Errorf("%s: the error says\n%q, want\n%q (ADR 0067 §7)", what, err, text)
	}
	if !want.ok(err) {
		f.t.Errorf("%s: the error is %v, want %s (ADR 0067 §7, §9)", what, err, want.what)
	}
}

// wantRequests checks every request since begin, in order. So it also shows that nothing
// was written.
func (f *filesystem) wantRequests(what string, want ...string) {
	f.t.Helper()
	var got []string
	for _, r := range f.store.recorded() {
		got = append(got, r.String())
		if r.ctx.Value(marker{}) == nil {
			f.t.Errorf("%s: the request %v has another context, want that of the call (ADR 0067 §7)", what, r)
		}
	}
	if !slices.Equal(got, want) {
		f.t.Errorf("%s: the requests are\n%s\nwant\n%s\n(ADR 0067 §7, §9)", what, strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// wantLog checks the records since the last take. Their order is not compared.
func (f *filesystem) wantLog(what string, want ...record) {
	f.t.Helper()
	got := f.log.take()
	byMessage := func(a, b record) int { return strings.Compare(a.message, b.message) }
	slices.SortStableFunc(got, byMessage)
	want = slices.Clone(want)
	slices.SortStableFunc(want, byMessage)
	if len(got) != len(want) {
		f.t.Errorf("%s: the log has %d records, %v, want %d, %v (ADR 0067 §7, §9)", what, len(got), got, len(want), want)
		return
	}
	for i := range got {
		g, w := got[i], want[i]
		if g.level != w.level || g.message != w.message {
			f.t.Errorf("%s: the log has %v %q, want %v %q (ADR 0067 §9)", what, g.level, g.message, w.level, w.message)
			continue
		}
		if !maps.Equal(g.fields, w.fields) {
			f.t.Errorf("%s: the record %q has the fields %v, want %v (ADR 0067 §9)", what, g.message, g.fields, w.fields)
		}
	}
}

// wantRefused checks an Open that fails: its error, a nil Volume, its requests, and that
// it logged nothing. text is the whole text.
func (f *filesystem) wantRefused(ctx context.Context, what string, m mode, text string, want check, requests ...string) {
	f.t.Helper()
	f.store.begin()
	v, err := f.open(ctx, m)
	if v != nil {
		f.t.Errorf("%s: Open gives a Volume beside the error %v, want nil (ADR 0067 §7)", what, err)
	}
	f.wantError(what+": Open", err, text, want)
	f.wantRequests(what+": Open", requests...)
	f.wantLog(what + ": an Open that fails")
}

// fault is an fsinfo that cannot be used. ADR 0067 §9 asks for the same error from Open
// and from Refresh.
type fault struct {
	what string

	// set makes the next read of fsinfo give this fault. The fsinfo is like i but for the
	// fault. So many other reads come before that one.
	set func(f *filesystem, i *fsinfo.Info, others int)

	// text is what follows the name of the store. If it is empty, that is ": " and the
	// error that OpenFsinfo or Decode gives for the same bytes.
	text string

	want check
}

// wantText is the text that the error must have, once set has run.
func (f *filesystem) wantText(x fault) string {
	f.t.Helper()
	if x.text != "" {
		return f.store.Name() + x.text
	}
	object, _, ok := f.store.object(fsinfoKey)
	if !ok {
		f.t.Fatalf("%s: this test has no fsinfo", x.what)
	}
	payload, err := f.sealer.OpenFsinfo(object)
	if err == nil {
		_, err = fsinfo.Decode(payload)
	}
	if err == nil {
		f.t.Fatalf("%s: the fsinfo of this test is sound", x.what)
	}
	return f.store.Name() + ": " + err.Error()
}

// ofPayload is the set of a fault in the payload.
func ofPayload(change func(payload []byte) []byte) func(f *filesystem, i *fsinfo.Info, others int) {
	return func(f *filesystem, i *fsinfo.Info, _ int) {
		f.t.Helper()
		f.putPayload(change(f.encode(i)))
	}
}

// ofObject is the set of a fault in the envelope.
func ofObject(change func(object []byte) []byte) func(f *filesystem, i *fsinfo.Info, others int) {
	return func(f *filesystem, i *fsinfo.Info, _ int) {
		f.t.Helper()
		f.store.set(fsinfoKey, change(f.seal(f.encode(i))))
	}
}

func lastBitChanged(object []byte) []byte {
	object[len(object)-1] ^= 1
	return object
}

// faults are those that both kinds of mount meet.
func faults() []fault {
	const noETag = " returned no ETag for fsinfo, so strata cannot tell one version of it from another"
	return []fault{
		{"a changed bit", ofObject(lastBitChanged), "", is(seal.ErrCorrupt)},
		{"an fsinfo of ten bytes", ofObject(func([]byte) []byte { return []byte("0123456789") }), "", is(seal.ErrCorrupt)},
		{"the fsinfo of another filesystem", func(f *filesystem, i *fsinfo.Info, _ int) {
			f.t.Helper()
			other := newFilesystem(f.t, f.key != nil)
			id := other.sealer.Config().ID
			f.log.forbid("the id of another filesystem", id[:])
			payload := f.encode(i)
			f.forbidIDs(payload)
			f.store.set(fsinfoKey, other.seal(payload))
		}, "", is(seal.ErrCorrupt, seal.ErrOtherConfig)},
		{"an fsinfo of 65,537 bytes", ofObject(func([]byte) []byte { return make([]byte, 65_537) }),
			": fsinfo is too long: the stored bytes are damaged or altered", is(seal.ErrCorrupt)},
		{"an fsinfo of format 4", ofObject(func(object []byte) []byte {
			object[4], object[5] = 0, 4
			return object
		}), ": fsinfo: " + formatFour, asFormat(4)},
		{"level 0", ofPayload(func(p []byte) []byte { return atLevel(p, 0) }), "", is(fsinfo.ErrDamaged)},
		{"a window of 0", ofPayload(noWindow), "", is(fsinfo.ErrDamaged)},
		{"a byte after the payload of level 1", ofPayload(func(p []byte) []byte { return atLevel(p, 1, 0) }), "", is(fsinfo.ErrDamaged)},
		{"a damaged active root", ofPayload(func(p []byte) []byte {
			p[offActive+recType] = 0
			return p
		}), "", is(fsinfo.ErrDamaged, inode.ErrDamaged)},
		{"a newer active root", ofPayload(func(p []byte) []byte { return newerRecord(p, offActive) }),
			": " + newerActiveText, asNewer()},
		{"a newer retained root", func(f *filesystem, i *fsinfo.Info, _ int) {
			f.t.Helper()
			i = cloneInfo(i)
			i.Retained = []fsinfo.Root{{Epoch: i.Epoch - 1, Time: 1, File: activeRoot(200)}}
			f.putPayload(newerRecord(f.encode(i), offRoots+rootRecord))
		}, "", asNewer()},
		{"no ETag", func(f *filesystem, i *fsinfo.Info, others int) {
			f.t.Helper()
			f.put(i)
			f.store.scriptRead(others, readScript{noETag: true})
		}, noETag, asNone()},
		{"no ETag, and a changed bit", func(f *filesystem, i *fsinfo.Info, others int) {
			f.t.Helper()
			f.store.set(fsinfoKey, lastBitChanged(f.seal(f.encode(i))))
			f.store.scriptRead(others, readScript{noETag: true})
		}, noETag, asNone()},
		{"a read that fails", func(f *filesystem, i *fsinfo.Info, others int) {
			f.t.Helper()
			f.put(i)
			f.store.scriptRead(others, readScript{err: errFailed})
		}, ": fsinfo cannot be read: the fake store answers 500", is(errFailed)},
	}
}

// higherFaults are those of level 2, which only a read-only mount meets. A writable one
// refuses the level first.
func higherFaults() []fault {
	return []fault{
		{"a newer active root at level 2", ofPayload(func(p []byte) []byte { return atLevel(newerRecord(p, offActive), 2, 1, 2, 3) }),
			": " + newerActiveText, asNewer()},
		{"a window of 0 at level 2", ofPayload(func(p []byte) []byte { return atLevel(noWindow(p), 2, 1, 2, 3) }),
			"", is(fsinfo.ErrDamaged)},
	}
}
