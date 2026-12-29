package inspect

// How a filesystem is opened: by the code of a read-only mount, over a bucket that nothing
// can be written to.
//
// Spec: docs/adr/0070-strata-only-mounts-and-strata-admin-describes-and-checks-a-filesystem.md §3, §4

import (
	"context"
	"fmt"
	"log/slog"

	"strata/internal/block"
	"strata/internal/fsinfo"
	"strata/internal/inode"
	"strata/internal/seal"
	"strata/internal/store"
	"strata/internal/tree"
	"strata/internal/volume"
)

// Filesystem is a filesystem that Open has read. There is nothing to close.
type Filesystem struct {
	bucket  reader
	isLocal bool // the bucket is a local directory
	volume  *volume.Volume
	codec   inode.Codec
	data    tree.Layout

	// state is what Open found. Refresh moves the base of the Volume, and a check is of this
	// state all the same.
	state *fsinfo.Info
}

// Open reads what a read-only mount reads at its start, and refuses what that refuses, with the
// same error. It judges a refusal for damage twice (§4).
func Open(ctx context.Context, o Options) (*Filesystem, Description, error) {
	// volume.Open has the same rules. They stand here too, because strata-config is read
	// before it is called.
	switch {
	case o.Bucket == nil || o.Log == nil:
		return nil, Description{}, volume.ErrInvalid
	case o.Encrypted && o.Key == nil:
		return nil, Description{}, seal.ErrNoKey
	case !o.Encrypted && o.Key != nil:
		return nil, Description{}, volume.ErrInvalid
	}
	f, d, err := open(ctx, o)
	if IsDamage(err) {
		// A creation that runs at this moment looks like damage, and so does one wrong
		// answer of the store.
		f, d, err = open(ctx, o)
	}
	return f, d, err
}

// open is one try of Open.
func open(ctx context.Context, o Options) (*Filesystem, Description, error) {
	b := newReader(o.Bucket)
	d := describe(ctx, b, o)
	v, err := volume.Open(ctx, volume.Options{
		Objects:   b,
		Encrypted: o.Encrypted,
		Key:       o.Key,
		ReadOnly:  true,
		Log:       slog.New(quietHandler{o.Log.Handler()}),
	})
	if err != nil {
		return nil, d, err
	}
	config := seal.UnverifiedConfig(v.Sealer().Config())
	d = Description{Config: &config, IsVerified: true, Info: v.Info()}

	f := &Filesystem{bucket: b, isLocal: isLocal(o.Bucket), volume: v, state: d.Info}
	if f.data, err = tree.DataLayout(config.MaxChunk); err != nil {
		return nil, d, fmt.Errorf("inspect: the layout of the data: %w", err)
	}
	if f.codec, err = inode.NewCodec(f.data); err != nil {
		return nil, d, fmt.Errorf("inspect: the codec of the records: %w", err)
	}
	if err := f.readRootDirectory(ctx); err != nil {
		return nil, d, err
	}
	return f, d, nil
}

// describe reads strata-config. What it cannot read or judge it leaves out: volume.Open
// reads the same object, and has the words for what is wrong.
func describe(ctx context.Context, b reader, o Options) Description {
	object, err := b.Get(store.WithMaxBytes(ctx, seal.MaxConfigObject), seal.ConfigObjectKey)
	if err != nil {
		return Description{}
	}
	config, err := seal.ReadUnverifiedConfig(object)
	if err != nil {
		return Description{}
	}
	// ReadUnverifiedConfig has verified the check of a plain one.
	d := Description{Config: &config, IsVerified: !config.Encrypted}
	if config.Encrypted && o.Encrypted {
		_, err := seal.UnlockKeyed(object, o.Key)
		d.IsVerified = err == nil
	}
	return d
}

// readRootDirectory is the last step of a mount's start.
func (f *Filesystem) readRootDirectory(ctx context.Context) error {
	layer, err := block.New(block.Options{Objects: block.ReadOnly(f.bucket), Sealer: f.volume.Sealer()})
	if err != nil {
		return fmt.Errorf("inspect: the block layer: %w", err)
	}
	defer layer.Close()
	records, err := inode.NewFile(layer, f.codec)
	if err != nil {
		return fmt.Errorf("inspect: the inode file: %w", err)
	}
	if _, err := volume.RootDirectory(ctx, records, f.codec, f.state.Active); err != nil {
		return fmt.Errorf("%s: %w", f.bucket.name, err)
	}
	return nil
}

// reader makes volume.Objects of a Bucket. It does not embed the Bucket, so that nothing
// but these methods can be reached through it.
type reader struct {
	bucket Bucket
	name   string
}

var _ volume.Objects = reader{}

// newReader uses the name of the store that the operator gave, as internal/volume does,
// which can no longer see a store.ReadOnly behind the reader.
func newReader(b Bucket) reader {
	if r, ok := b.(store.ReadOnly); ok {
		return reader{bucket: b, name: r.Store.Name()}
	}
	return reader{bucket: b, name: b.Name()}
}

func (r reader) Get(ctx context.Context, key string) ([]byte, error) {
	return r.bucket.Get(ctx, key)
}

func (r reader) GetWithETag(ctx context.Context, key string) ([]byte, string, error) {
	return r.bucket.GetWithETag(ctx, key)
}

func (r reader) Head(ctx context.Context, key string) (store.ObjectInfo, error) {
	return r.bucket.Head(ctx, key)
}

func (r reader) List(ctx context.Context, prefix, after string, max int) ([]store.ObjectInfo, error) {
	return r.bucket.List(ctx, prefix, after, max)
}

func (r reader) Name() string { return r.name }

func (r reader) Put(context.Context, string, []byte) error { return store.ErrUnsupported }

func (r reader) PutIfMatch(context.Context, string, []byte, string) (string, error) {
	return "", store.ErrUnsupported
}

// isLocal reports whether b is a local directory. Each listing of one reads all of it.
func isLocal(b Bucket) bool {
	if r, ok := b.(store.ReadOnly); ok {
		_, ok := r.Store.(*store.Local)
		return ok
	}
	_, ok := b.(*store.Local)
	return ok
}

// quietHandler drops the lines of internal/volume at Error. They speak of a mount, and the
// same fault comes back as an error.
type quietHandler struct{ slog.Handler }

func (h quietHandler) Enabled(ctx context.Context, level slog.Level) bool {
	return level < slog.LevelError && h.Handler.Enabled(ctx, level)
}

func (h quietHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	return quietHandler{h.Handler.WithAttrs(attrs)}
}

func (h quietHandler) WithGroup(name string) slog.Handler {
	return quietHandler{h.Handler.WithGroup(name)}
}
