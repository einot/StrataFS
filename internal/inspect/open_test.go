package inspect_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"testing"

	"strata/internal/block"
	"strata/internal/dir"
	"strata/internal/fsinfo"
	"strata/internal/inode"
	"strata/internal/inspect"
	"strata/internal/seal"
	"strata/internal/store"
	"strata/internal/tree"
	"strata/internal/volume"
)

// openAsMount does what a read-only mount does at its start (ADR 0070 §4), over the same objects. isRoot says that the
// error is that of volume.RootDirectory, which does not name the store.
func openAsMount(t testing.TB, objects volume.Objects, secret []byte) (isRoot bool, err error) {
	t.Helper()
	ctx := context.Background()
	o := volume.Options{Objects: objects, ReadOnly: true, Log: quiet()}
	if secret != nil {
		o.Encrypted, o.Key = true, newKey(t, secret)
	}
	v, err := volume.Open(ctx, o)
	if err != nil {
		return false, err
	}
	layer, err := block.New(block.Options{Objects: block.ReadOnly(objects), Sealer: v.Sealer()})
	must(t, "block.New", err)
	defer layer.Close()
	layout, err := tree.DataLayout(v.Sealer().Config().MaxChunk)
	must(t, "DataLayout", err)
	codec, err := inode.NewCodec(layout)
	must(t, "NewCodec", err)
	inodes, err := inode.NewFile(layer, codec)
	must(t, "NewFile", err)
	_, err = volume.RootDirectory(ctx, inodes, codec, v.Info().Active)
	return true, err
}

// described is how much of a Description there is.
type described struct{ config, verified, info bool }

// refusal is a bucket that a mount refuses.
type refusal struct {
	name   string
	secret []byte // of the filesystem
	key    []byte // that Open gets
	change func(*bucket)

	isRoot   bool // volume.RootDirectory refuses, and not volume.Open
	isDamage bool
	want     described

	// noETag says that the store gives no ETag. The ADR does not say if Info is then set.
	noETag bool
}

// withoutETag is a store that gives no ETag.
type withoutETag struct{ store.Store }

func (s withoutETag) GetWithETag(ctx context.Context, key string) ([]byte, string, error) {
	p, _, err := s.Store.GetWithETag(ctx, key)
	return p, "", err
}

// fsinfoOfAnother puts the fsinfo of another filesystem in this one.
func fsinfoOfAnother(b *bucket) {
	b.change(fsinfoKey, func([]byte) []byte {
		p, err := newBucket(b.t, b.secret, seal.CompressionNone).object(fsinfoKey)
		must(b.t, "the fsinfo of another filesystem", err)
		return p
	})
}

func loseConfig(b *bucket) { b.lose(configKey) }

// patchRoot changes the record of the root directory.
func patchRoot(change func(raw []byte)) func(*bucket) {
	return func(b *bucket) { b.edit(func(s *stock) { s.patchRecord(inode.Root, change) }) }
}

// firstInodeBlock changes the block that has the record of the root directory.
func firstInodeBlock(change func([]byte) []byte) func(*bucket) {
	return func(b *bucket) { b.change(b.view().inodeBlock(0).key(), change) }
}

func toNothing([]byte) []byte { return nil }

var (
	ofConfig = described{config: true, verified: true}
	ofAll    = described{config: true, verified: true, info: true}
)

var refusals = []refusal{
	{name: "an empty bucket", change: (*bucket).empty},
	{name: "a foreign object", change: func(b *bucket) { b.empty(); b.put("photo.jpg", []byte("x")) }},
	{name: "format 2", change: func(b *bucket) { b.empty(); b.put("root", []byte("x")) }},
	{name: "no strata-config", change: loseConfig, isDamage: true},
	{name: "no strata-config and no fsinfo", change: func(b *bucket) { b.lose(configKey); b.lose(fsinfoKey) }, isDamage: true},
	{name: "no fsinfo", change: func(b *bucket) { b.lose(fsinfoKey) }, isDamage: true, want: ofConfig},
	{name: "a damaged strata-config", change: func(b *bucket) { b.change(configKey, damaged) }, isDamage: true},
	{name: "a damaged fsinfo", change: func(b *bucket) { b.change(fsinfoKey, damaged) }, isDamage: true, want: ofConfig},
	{name: "a damaged fsinfo, encrypted", secret: secretOf(1), key: secretOf(1), change: func(b *bucket) { b.change(fsinfoKey, damaged) },
		isDamage: true, want: ofConfig},
	{name: "a wrong key", secret: secretOf(1), key: secretOf(2), change: func(*bucket) {}, want: described{config: true}},
	{name: "no key", secret: secretOf(1), change: func(*bucket) {}, want: described{config: true}},
	{name: "a key for a plain filesystem", key: secretOf(1), change: func(*bucket) {}, want: ofConfig},
	{name: "strata-config of format 4", change: func(b *bucket) {
		b.put(configKey, []byte("strata filesystem configuration\nformat 4\n"))
	}},
	{name: "fsinfo of format 4", change: func(b *bucket) {
		// The format is in the bytes 4 and 5 of the object (ADR 0062 §5).
		b.change(fsinfoKey, func(p []byte) []byte { p[5] = 4; return p })
	}, want: ofConfig},
	{name: "the fsinfo of another filesystem", change: fsinfoOfAnother, isDamage: true, want: ofConfig},
	{name: "the fsinfo of another filesystem, encrypted", secret: secretOf(1), key: secretOf(1), change: fsinfoOfAnother, isDamage: true,
		want: ofConfig},
	{name: "an fsinfo without an ETag", change: func(*bucket) {}, want: ofConfig, noETag: true},
	{name: "a newer retained root at level 1", change: func(b *bucket) { b.putInfo(func(*fsinfo.Info) {}, newerRetained) }, want: ofConfig},

	{name: "the first block of the inode file is missing", change: firstInodeBlock(toNothing), isRoot: true, isDamage: true, want: ofAll},
	{name: "the first block of the inode file is damaged", change: firstInodeBlock(damaged), isRoot: true, isDamage: true, want: ofAll},
	{name: "the first block of the inode file is newer", change: firstInodeBlock(newerBody(4)), isRoot: true, want: ofAll},
	{name: "the node of the inode file is missing", change: func(b *bucket) {
		nodes, _ := b.view().inodeFile()
		b.lose(at(b.t, "a node of the inode file", nodes, 0).key())
	}, isRoot: true, isDamage: true, want: ofAll},
	{name: "the root directory has a damaged record", change: patchRoot(func(raw []byte) { raw[9] = 9 }), isRoot: true, isDamage: true,
		want: ofAll},
	{name: "the root directory has a newer record", change: patchRoot(asNewerRecord), isRoot: true, want: ofAll},
}

// bucket makes the bucket of a refusal.
func (r refusal) bucket(t testing.TB) *bucket {
	t.Helper()
	b := newBucket(t, r.secret, seal.CompressionNone)
	b.edit(buildRich)
	r.change(b)
	b.noETag = r.noETag
	return b
}

// wantRefusal compares the error of inspect.Open with that of a mount over the same objects.
func (r refusal) wantRefusal(t *testing.T, bk inspect.Bucket, objects volume.Objects, name string) {
	t.Helper()
	isRoot, mount := openAsMount(t, objects, r.key)
	if mount == nil || isRoot != r.isRoot {
		t.Fatalf("a mount refuses with %v, of RootDirectory %v, and the test needs a refusal of RootDirectory %v", mount, isRoot, r.isRoot)
	}
	want := mount.Error()
	if isRoot {
		want = name + ": " + want
	}
	f, d, err := openOn(t, bk, r.key)
	if err == nil || err.Error() != want {
		t.Fatalf("Open = %v, want the text of a mount, %q (ADR 0070 §4)", err, want)
	}
	if f != nil {
		t.Error("Open gave a filesystem beside an error")
	}
	if inspect.IsDamage(err) != r.isDamage {
		t.Errorf("IsDamage(%v) = %v, want %v (ADR 0070 §4)", err, !r.isDamage, r.isDamage)
	}
	got := described{d.Config != nil, d.IsVerified, d.Info != nil}
	if r.noETag {
		got.info = r.want.info
	}
	if got != r.want {
		t.Errorf("beside %v there is %+v of the description, want %+v (ADR 0070 §3)", err, got, r.want)
	}
}

// TestOpenRefusesAsAMount is test 9 of ADR 0070 §11: Open refuses what a read-only mount refuses, with the same text.
func TestOpenRefusesAsAMount(t *testing.T) {
	t.Parallel()
	for _, r := range refusals {
		parallel(t, r.name, func(t *testing.T) {
			b := r.bucket(t)
			r.wantRefusal(t, reading{b}, writing{b}, bucketName)
		})
		parallel(t, r.name+", in a store.ReadOnly", func(t *testing.T) {
			// The name is that of the store in it.
			local := localCopy(t, r.bucket(t).snapshot())
			ro := store.ReadOnly{Store: local}
			if r.noETag {
				ro.Store = withoutETag{local}
			}
			r.wantRefusal(t, ro, ro, local.Name())
		})
	}
}

// TestOpenAcceptsAsAMount is the other half of test 9 of ADR 0070 §11.
func TestOpenAcceptsAsAMount(t *testing.T) {
	t.Parallel()
	for name, change := range map[string]func(*bucket){
		"sound":              func(*bucket) {},
		"a level":            func(b *bucket) { b.putInfo(func(*fsinfo.Info) {}, func(p []byte) { p[offLevel+3] = 2 }) },
		"the snapshot table": func(b *bucket) { b.putInfo(func(i *fsinfo.Info) { i.Snapshots[200] = 1 }, nil) },
		"damage in the root directory": func(b *bucket) {
			b.lose(b.view().leaf(inode.Root, 0).key())
		},
	} {
		for _, secret := range [][]byte{nil, secretOf(1)} {
			parallel(t, fmt.Sprintf("%s, encrypted %v", name, secret != nil), func(t *testing.T) {
				r := refusal{secret: secret, change: change}
				b := r.bucket(t)
				if _, err := openAsMount(t, writing{b}, secret); err != nil {
					t.Fatalf("a mount refuses with %v, and the test needs a bucket that it accepts", err)
				}
				f, d, err := openOn(t, reading{b}, secret)
				if err != nil || f == nil {
					t.Fatalf("Open = %p, %v, want a filesystem and nil, as for a mount (ADR 0070 §4)", f, err)
				}
				if d.Config == nil || !d.IsVerified || d.Info == nil || d.Config.Encrypted != (secret != nil) {
					t.Errorf("the description is %+v, want all of it (ADR 0070 §3)", d)
				}
			})
		}
	}
}

// TestOpenJudgesItsOptions covers the comment of inspect.Options in ADR 0070 §3: the errors of volume.Open, and no request.
func TestOpenJudgesItsOptions(t *testing.T) {
	t.Parallel()
	b := plainBucket(t, buildRich)
	key := newKey(t, secretOf(1))
	for _, c := range []struct {
		name string
		got  inspect.Options
		want volume.Options
	}{
		{"no Bucket", inspect.Options{Log: quiet()}, volume.Options{ReadOnly: true, Log: quiet()}},
		{"no Log", inspect.Options{Bucket: reading{b}}, volume.Options{ReadOnly: true, Objects: writing{b}}},
		{"Encrypted without a Key", inspect.Options{Bucket: reading{b}, Log: quiet(), Encrypted: true},
			volume.Options{ReadOnly: true, Objects: writing{b}, Log: quiet(), Encrypted: true}},
		{"a Key without Encrypted", inspect.Options{Bucket: reading{b}, Log: quiet(), Key: key},
			volume.Options{ReadOnly: true, Objects: writing{b}, Log: quiet(), Key: key}},
	} {
		_, want := volume.Open(context.Background(), c.want)
		if want == nil {
			t.Fatalf("%s: volume.Open = nil, and the test needs an error", c.name)
		}
		b.seen()
		f, _, err := inspect.Open(context.Background(), c.got)
		if err == nil || err.Error() != want.Error() || f != nil {
			t.Errorf("%s: Open = %p, %v, want nil and %q (ADR 0070 §3)", c.name, f, err, want)
		}
		if made := b.seen(); len(made) != 0 {
			t.Errorf("%s: Open made the requests %v, want none (ADR 0070 §3)", c.name, made)
		}
	}
}

// levels counts the records of a log by their level.
type levels struct {
	mu    sync.Mutex
	count map[slog.Level]int
}

func (l *levels) Enabled(context.Context, slog.Level) bool { return true }
func (l *levels) WithAttrs([]slog.Attr) slog.Handler       { return l }
func (l *levels) WithGroup(string) slog.Handler            { return l }

func (l *levels) Handle(_ context.Context, r slog.Record) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.count == nil {
		l.count = make(map[slog.Level]int)
	}
	l.count[r.Level]++
	return nil
}

func (l *levels) of(level slog.Level) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.count[level]
}

// TestOpenJudgesDamageTwice covers ADR 0070 §4: one wrong answer of the store is never called damage. A level is a
// warning, and no line is at Error.
func TestOpenJudgesDamageTwice(t *testing.T) {
	t.Parallel()
	b := plainBucket(t, buildRich)
	for _, key := range []string{configKey, fsinfoKey, b.view().inodeBlock(0).key()} {
		for name, fault := range map[string]answer{"damaged": asDamaged, "missing": asMissing} {
			b.script(key, fault, asSound)
			if _, _, err := openOn(t, reading{b}, nil); err != nil {
				t.Errorf("%s is %s once: Open = %v, want nil (ADR 0070 §4)", key, name, err)
			}
		}
	}

	var log levels
	b.script(fsinfoKey, asDamaged)
	if _, _, err := inspect.Open(context.Background(), inspect.Options{Bucket: reading{b}, Log: slog.New(&log)}); err == nil {
		t.Error("Open with a damaged fsinfo = nil, want an error")
	}
	b.script(fsinfoKey)
	if n := log.of(slog.LevelError); n != 0 {
		t.Errorf("Open logged %d lines at Error, want none (ADR 0070 §4)", n)
	}

	b.putInfo(func(*fsinfo.Info) {}, func(p []byte) { p[offLevel+3] = 2 })
	_, _, err := inspect.Open(context.Background(), inspect.Options{Bucket: reading{b}, Log: slog.New(&log)})
	if err != nil || log.of(slog.LevelWarn) == 0 {
		t.Errorf("Open with the level 2 = %v and logged %d warnings, want nil and a warning (ADR 0070 §4)", err, log.of(slog.LevelWarn))
	}
}

// TestIsDamage is the list of errors of test 9 in ADR 0070 §11.
func TestIsDamage(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		err  error
		want bool
	}{
		{volume.ErrLost, true},
		{seal.ErrConfigDamaged, true},
		{seal.ErrCorrupt, true},
		{seal.ErrOtherConfig, true},
		{fsinfo.ErrDamaged, true},
		{block.ErrMissing, true},
		{block.ErrDamaged, true},
		{tree.ErrMalformed, true},
		{dir.ErrMalformed, true},
		{inode.ErrDamaged, true},

		{seal.ErrNewer, false},
		{&seal.UnknownFormatError{Format: 4}, false},
		{&fsinfo.LevelError{Level: 2}, false},
		{store.ErrNotFound, false},
		{block.ErrFault, false},
		{context.Canceled, false},
		{context.DeadlineExceeded, false},
		{volume.ErrOlder, false},
		{inspect.ErrMemory, false},
		{inspect.ErrIncomplete, false},
		{inspect.ErrNoAnswer, false},
		{inspect.ErrReplaced, false},
		{errStore, false},
	} {
		for _, err := range []error{c.err, fmt.Errorf("around it: %w", c.err), errors.Join(errOther, c.err)} {
			if inspect.IsDamage(err) != c.want {
				t.Errorf("IsDamage(%v) = %v, want %v (ADR 0070 §4)", err, !c.want, c.want)
			}
		}
	}
	if inspect.IsDamage(nil) {
		t.Error("IsDamage(nil) = true, want false")
	}
}

// TestDescription covers what Open says of a sound filesystem (ADR 0070 §3).
func TestDescription(t *testing.T) {
	t.Parallel()
	b := newBucket(t, secretOf(1), seal.CompressionDeflate)
	b.edit(buildRich)
	want := b.volume()
	_, d, err := openOn(t, reading{b}, b.secret)
	must(t, "Open", err)
	config := want.Sealer().Config()
	if d.Config == nil || d.Config.ID != config.ID || d.Config.MaxChunk != chunkSize || !d.Config.Encrypted ||
		d.Config.Compression != seal.CompressionDeflate {
		t.Errorf("Config = %+v, want that of the filesystem, %+v", d.Config, config)
	}
	if d.Info == nil {
		t.Fatal("Info = nil, want that of the filesystem")
	}
	got, err := d.Info.Encode()
	must(t, "Encode of Info", err)
	stored, err := want.Info().Encode()
	must(t, "Encode of the stored Info", err)
	if !bytes.Equal(got, stored) {
		t.Errorf("Info = %+v, want %+v", d.Info, want.Info())
	}
}
