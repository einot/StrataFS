package block

// The Layer: what it is made of, what it asks of a bucket and of a local cache,
// and how it names a block. fetch.go has the fetches.
//
// Spec: docs/adr/0063-the-block-layer-checks-every-fetch-bounds-what-it-holds-and-decides-every-upload.md §2, §10, §12, §13, §20

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"strata/internal/seal"
	"strata/internal/store"
)

// The defaults of ADR 0063 §13. CacheBytes has none, since 0 caches nothing.
const (
	defaultFetches              = 32
	defaultUploads              = 32
	defaultFetchBytes     int64 = 256 << 20
	defaultUploadBytes    int64 = 256 << 20
	defaultKnownEntries         = 1 << 18
	defaultSuspectEntries       = 1 << 16
)

// waitingPrefetches is how many prefetch flights may wait. It is no option.
const waitingPrefetches = 256

// maxMetaPlaintext is the largest plaintext of a block that is not data, in
// bytes. The sealer exports no limit of a plaintext, so it stands here too.
const maxMetaPlaintext = 65536

// Objects is all that the layer may ask of a bucket. Every store.Store is one.
// It has no Delete, so this layer cannot delete a block.
//
// Every method is safe for concurrent use, and returns soon after its ctx ends,
// since Close waits for it. Get obeys store.WithMaxBytes, as store.Store does. No
// method may call a method of the Layer.
type Objects interface {
	Get(ctx context.Context, key string) ([]byte, error)
	Head(ctx context.Context, key string) (store.ObjectInfo, error)
	Put(ctx context.Context, key string, data []byte) error
}

var _ Objects = store.Store(nil)

// Tier is a local cache of stored bodies. The layer trusts nothing that it
// returns.
//
// Every method is safe for concurrent use, also for one Ref. The layer calls them
// in the goroutine of the flight or of the Store, with no lock held, and none
// after Close has returned. It adds no timeout. No method may call a method of
// the Layer.
type Tier interface {
	// Get returns the body stored for r, at most max bytes of it, and whether it
	// has one. It returns soon after ctx ends, since Close waits for it.
	Get(ctx context.Context, r Ref, max int64) ([]byte, bool)

	// Put offers a body. It returns soon, does not wait for slow I/O, and may
	// ignore the offer. It may keep body, and never changes it.
	Put(r Ref, body []byte)

	// Drop removes the entry of r. It returns soon, and does not wait for slow I/O.
	Drop(r Ref)
}

// Options configures a Layer. Objects and Sealer are required. A zero number
// selects its default, except for CacheBytes.
type Options struct {
	Objects        Objects
	Sealer         seal.Sealer
	Log            *slog.Logger // nil logs nothing
	CacheBytes     int64        // 0 caches nothing
	Fetches        int          // GETs at once
	Uploads        int          // stores at once
	FetchBytes     int64        // memory reserved for fetches at once
	UploadBytes    int64        // memory reserved for stores at once
	KnownEntries   int
	SuspectEntries int
	HeadData       bool // no effect yet
	HeadMeta       bool // no effect yet
	Tier           Tier // nil for none
}

// resolved returns o with its defaults filled in. It refuses a missing Objects or
// Sealer and a negative number, with an error that names the field.
func (o Options) resolved() (Options, error) {
	if o.Objects == nil {
		return Options{}, errors.New("block: Objects is nil")
	}
	if o.Sealer == nil {
		return Options{}, errors.New("block: Sealer is nil")
	}
	for _, err := range []error{
		resolveNumber("CacheBytes", &o.CacheBytes, 0),
		resolveNumber("Fetches", &o.Fetches, defaultFetches),
		resolveNumber("Uploads", &o.Uploads, defaultUploads),
		resolveNumber("FetchBytes", &o.FetchBytes, defaultFetchBytes),
		resolveNumber("UploadBytes", &o.UploadBytes, defaultUploadBytes),
		resolveNumber("KnownEntries", &o.KnownEntries, defaultKnownEntries),
		resolveNumber("SuspectEntries", &o.SuspectEntries, defaultSuspectEntries),
	} {
		if err != nil {
			return Options{}, err
		}
	}
	return o, nil
}

// resolveNumber replaces a zero by its default, and refuses a negative number.
func resolveNumber[T int | int64](field string, n *T, byDefault T) error {
	if *n < 0 {
		return fmt.Errorf("block: %s is negative: %d", field, *n)
	}
	if *n == 0 {
		*n = byDefault
	}
	return nil
}

// Layer fetches the blocks of one filesystem. Every method is safe for concurrent
// use.
//
// It holds no lock and no state of its own: the cache, the knowledge and the
// scheduler each guard theirs, and no other field changes after New.
type Layer struct {
	cache     *cache
	knowledge *knowledge
	scheduler *scheduler

	objects Objects
	sealer  seal.Sealer
	config  seal.Config // the sealer's, read once
	tier    Tier        // nil for none
	log     *slog.Logger
}

// New returns a Layer that serves. It makes no request. The caller calls Close
// when it is done with it.
func New(o Options) (*Layer, error) {
	o, err := o.resolved()
	if err != nil {
		return nil, err
	}
	c := newCache(o.CacheBytes)
	return &Layer{
		cache:     c,
		knowledge: newKnowledge(o.KnownEntries, o.SuspectEntries),
		scheduler: newScheduler(schedulerConfig{
			Cache:             c,
			Log:               o.Log,
			Fetches:           o.Fetches,
			FetchBytes:        o.FetchBytes,
			WaitingPrefetches: waitingPrefetches,
			Uploads:           o.Uploads,
			UploadBytes:       o.UploadBytes,
		}),
		objects: o.Objects,
		sealer:  o.Sealer,
		config:  o.Sealer.Config(),
		tier:    o.Tier,
		log:     o.Log,
	}, nil
}

// maxPlaintext is the largest plaintext of the valid kind k, in bytes. It is not
// the sealer's MaxBody, which also counts the tag of an encrypted body.
func (l *Layer) maxPlaintext(k seal.Kind) int64 {
	if k == seal.KindData {
		return int64(l.config.MaxChunk)
	}
	return maxMetaPlaintext
}

// Name returns the Ref that plaintext has as kind k. It makes no request and
// changes nothing, and works on a closed layer too. An invalid kind or a
// plaintext above the kind's limit gives an error that wraps ErrInvalid. No error
// is an *Error, since there is no Ref to put in one.
func (l *Layer) Name(k seal.Kind, plaintext []byte) (Ref, error) {
	// The sealer refuses both too, but with no error that tells them from a fault
	// of its own.
	if !k.Valid() {
		return Ref{}, fmt.Errorf("%w: %s is not a kind of block", ErrInvalid, k)
	}
	if n, limit := int64(len(plaintext)), l.maxPlaintext(k); n > limit {
		return Ref{}, fmt.Errorf("%w: %d bytes is above the limit of %d for kind %s", ErrInvalid, n, limit, k)
	}
	name, err := l.sealer.Name(k, plaintext)
	if err != nil {
		return Ref{}, err
	}
	return Ref{Kind: k, Name: name}, nil
}

// StopPrefetch withdraws every prefetch request, and refuses new ones. A fetch
// that no caller of Fetch waits for is cancelled, and StopPrefetch does not wait
// for its end. Fetch goes on as before.
func (l *Layer) StopPrefetch() {
	l.scheduler.stopPrefetch()
}

// Close makes every waiting and every later Fetch return ErrClosed, and cancels
// the requests in flight. It returns when each of them has returned. After that
// the layer calls neither Objects nor Tier.
func (l *Layer) Close() {
	l.scheduler.close()
}
