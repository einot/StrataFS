package bucketfs

// How a mount begins, and the record of the counters, which runs as long as the mount.
//
// Spec: docs/adr/0069-the-new-backend-answers-each-call-from-one-view-and-a-read-waits-while-the-store-is-away.md §1

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"strata/internal/block"
	"strata/internal/budget"
	"strata/internal/inode"
	"strata/internal/point"
	"strata/internal/store"
	"strata/internal/tree"
	"strata/internal/volume"
)

// countersTime is the time from one look at the counters to the next.
const countersTime = 5 * time.Minute

// check refuses what no mount can run with.
func (o *Options) check() error {
	switch {
	case o.Objects == nil:
		return errors.New("bucketfs: Objects is nil")
	case o.Log == nil:
		return errors.New("bucketfs: Log is nil")
	case (o.TakePermit == nil) != (o.ReturnPermit == nil):
		return errors.New("bucketfs: TakePermit and ReturnPermit must both be set, or neither")
	}
	return nil
}

// Open opens the filesystem in the bucket. After an error nothing runs, and nothing is left to close.
// Its last act is the record "filesystem opened", which an Open that fails never logs (ADR 0069 §1).
func Open(ctx context.Context, o Options) (*FS, error) {
	if err := o.check(); err != nil {
		return nil, err
	}
	if o.Clock == nil {
		o.Clock = systemClock{}
	}
	v, err := volume.Open(ctx, volume.Options{
		Objects:            o.Objects,
		Encrypted:          o.Encrypted,
		Key:                o.Key,
		ReadOnly:           o.ReadOnly,
		AllowUnconditional: o.AllowUnconditional,
		Label:              o.Label,
		Log:                o.Log,
		Now:                o.Clock.Now,
	})
	if err != nil {
		return nil, err
	}
	// internal/point would refuse this too, but not say what is wrong.
	if least := budget.LeastMaxDirty(v.Sealer().Config().MaxChunk); o.MaxDirty < least {
		return nil, &MaxDirtyError{Given: o.MaxDirty, Least: least}
	}

	var blocks block.Objects = o.Objects
	if o.ReadOnly {
		blocks = block.ReadOnly(o.Objects)
	}
	layer, err := block.New(block.Options{
		Objects:    blocks,
		Sealer:     v.Sealer(),
		Log:        o.Log,
		CacheBytes: o.CacheBytes,
	})
	if err != nil {
		return nil, err
	}
	// Before the points start, since one could swap it.
	info := v.Info()
	f, err := mount(ctx, &o, v, layer)
	if err != nil {
		layer.Close()
		return nil, err
	}
	// The label comes from the bucket. The decoder of fsinfo bounds it, and the handler quotes it.
	o.Log.LogAttrs(ctx, slog.LevelInfo, "filesystem opened",
		slog.Uint64("level", uint64(info.Level)),
		slog.Uint64("epoch", info.Epoch),
		slog.String("stored", time.Unix(0, info.Time).UTC().Format("2006-01-02T15:04:05Z")),
		slog.String("writer", info.Label),
		slog.Bool("encrypted", o.Encrypted),
		slog.Bool("read_only", o.ReadOnly))
	return f, nil
}

// mount is the part of Open after the block layer. After an error nothing runs, and the
// caller closes the layer.
func mount(ctx context.Context, o *Options, v *volume.Volume, layer *block.Layer) (*FS, error) {
	config := v.Sealer().Config()
	layout, err := tree.DataLayout(config.MaxChunk)
	if err != nil {
		return nil, fmt.Errorf("bucketfs: the layout of the data: %w", err)
	}
	codec, err := inode.NewCodec(layout)
	if err != nil {
		return nil, fmt.Errorf("bucketfs: the codec of the records: %w", err)
	}
	records, err := inode.NewFile(layer, codec)
	if err != nil {
		return nil, fmt.Errorf("bucketfs: the inode file: %w", err)
	}
	root, err := volume.RootDirectory(ctx, records, codec, v.Info().Active)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", nameOf(o.Objects), err)
	}

	f := &FS{
		layer:          layer,
		sealer:         v.Sealer(),
		layout:         layout,
		codec:          codec,
		fsid:           config.FilesystemID(),
		root:           inode.EncodeHandle(inode.Root, root.Generation),
		asyncNamespace: o.AsyncNamespace,
		takePermit:     o.TakePermit,
		returnPermit:   o.ReturnPermit,
		clock:          o.Clock,
		log:            o.Log,
		health:         newStoreReads(o.Clock, o.Log),
		closing:        make(chan struct{}),
		countersEnded:  make(chan struct{}),
	}
	// It never returns an error: it ends the program instead.
	_, _ = rand.Read(f.verf[:])

	f.points, err = point.New(point.Config{
		Store:    point.NewBucket(v, layer),
		Blocks:   f.newFetcher(nil),
		Hasher:   v.Sealer(),
		MaxChunk: config.MaxChunk,
		MaxDirty: o.MaxDirty,
		Interval: o.Interval,
		ReadOnly: o.ReadOnly,
		Permit:   o.TakePermit,
		Clock:    o.Clock,
		Log:      o.Log,
	})
	if err != nil {
		return nil, fmt.Errorf("bucketfs: the consistency points cannot start: %w", err)
	}

	// The timer is asked for here and not in the goroutine, so that a test can move its
	// clock as soon as Open has returned.
	go f.recordCounters(f.clock.After(countersTime))
	return f, nil
}

// nameOf is the name of the store that the operator gave, as internal/volume has it: the
// wrapper only adds " (read-only)" to it.
func nameOf(o volume.Objects) string {
	if r, ok := o.(store.ReadOnly); ok {
		return r.Store.Name()
	}
	return o.Name()
}

// recordCounters logs the counters each time that tick fires and a count has changed since
// the last record. It ends with the mount.
func (f *FS) recordCounters(tick <-chan time.Time) {
	defer close(f.countersEnded)
	var last block.Stats
	for {
		select {
		case <-f.closing:
			return
		case <-tick:
		}
		if now := f.Stats(); now != last {
			f.logCounters(slog.LevelDebug, now)
			last = now
		}
		tick = f.clock.After(countersTime)
	}
}

func (f *FS) logCounters(level slog.Level, s block.Stats) {
	f.log.LogAttrs(context.Background(), level, "block layer counters",
		slog.Attr{Key: "data", Value: prefixCounters(&s.Data)},
		slog.Attr{Key: "meta", Value: prefixCounters(&s.Meta)},
		slog.Int("known_entries", s.KnownEntries),
		slog.Int("suspect_entries", s.SuspectEntries),
		slog.Int64("suspect_unrecorded", s.SuspectUnrecorded),
		slog.Int64("cache_data_bytes", s.CacheDataBytes),
		slog.Int64("cache_meta_bytes", s.CacheMetaBytes))
}

// prefixCounters is the group of one prefix.
func prefixCounters(s *block.PrefixStats) slog.Value {
	return slog.GroupValue(
		slog.Int64("gets", s.Gets),
		slog.Int64("get_bytes", s.GetBytes),
		slog.Int64("heads", s.Heads),
		slog.Int64("heads_found", s.HeadsFound),
		slog.Int64("puts", s.Puts),
		slog.Int64("put_bytes", s.PutBytes),
		slog.Int64("get_errors", s.GetErrors),
		slog.Int64("put_errors", s.PutErrors),
		slog.Int64("cache_hits", s.CacheHits),
		slog.Int64("cache_misses", s.CacheMisses),
		slog.Int64("fetch_joins", s.FetchJoins),
		slog.Int64("store_joins", s.StoreJoins),
		slog.Int64("skipped_known", s.SkippedKnown),
		slog.Int64("skipped_head", s.SkippedHead),
		slog.Int64("damaged", s.Damaged),
		slog.Int64("missing", s.Missing),
		slog.Int64("prefetches", s.Prefetches),
		slog.Int64("prefetch_refused", s.PrefetchRefused),
		slog.Int64("tier_hits", s.TierHits),
		slog.Int64("tier_misses", s.TierMisses),
		slog.Int64("tier_damaged", s.TierDamaged))
}
