package inspect_test

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"

	"strata/internal/inspect"
	"strata/internal/seal"
	"strata/internal/store"
)

// limitedRead is a Get or a GetWithETag, with the limit that its context carried.
type limitedRead struct {
	verb, key string
	max       int64
	hasMax    bool
}

// noting is a reading that also notes the limit of each read of a whole object.
type noting struct {
	reading

	mu    sync.Mutex
	reads []limitedRead
}

var _ inspect.Bucket = (*noting)(nil)

func (n *noting) note(ctx context.Context, verb, key string) {
	most, ok := store.MaxBytes(ctx)
	n.mu.Lock()
	defer n.mu.Unlock()
	n.reads = append(n.reads, limitedRead{verb: verb, key: key, max: most, hasMax: ok})
}

func (n *noting) Get(ctx context.Context, key string) ([]byte, error) {
	n.note(ctx, verbGet, key)
	return n.reading.Get(ctx, key)
}

func (n *noting) GetWithETag(ctx context.Context, key string) ([]byte, string, error) {
	n.note(ctx, verbETag, key)
	return n.reading.GetWithETag(ctx, key)
}

// all gives the reads so far.
func (n *noting) all() []limitedRead {
	n.mu.Lock()
	defer n.mu.Unlock()
	return slices.Clone(n.reads)
}

// TestEveryReadHasALimit: each read of a whole object says how much it accepts (ADR 0051 §2), in
// Open and in a check with the contents (ADR 0070). So an object that somebody made huge does not
// fill the memory. The limit of strata-config is in ADR 0062 §6, step 1, and that of fsinfo in
// ADR 0067 §4.
func TestEveryReadHasALimit(t *testing.T) {
	t.Parallel()
	for _, secret := range [][]byte{nil, secretOf(1)} {
		parallel(t, fmt.Sprintf("encrypted %v", secret != nil), func(t *testing.T) {
			b := newBucket(t, secret, seal.CompressionNone)
			b.edit(buildRich)
			bk := &noting{reading: reading{b}}
			f := mustOpenOn(t, bk, secret)
			out := run(t, context.Background(), f, inspect.CheckOptions{Contents: true}, nil)
			out.wantErr(t, "a sound filesystem", nil)
			out.wantFindings(t, "a sound filesystem")

			seen := map[string]int{}
			for _, r := range bk.all() {
				kind, want, ref := r.key, int64(0), ""
				switch {
				case r.key == configKey:
					want, ref = int64(seal.MaxConfigObject), "ADR 0062 §6, step 1"
				case r.key == fsinfoKey:
					want, ref = 65536, "ADR 0067 §4"
				case strings.HasPrefix(r.key, "b/"), strings.HasPrefix(r.key, "m/"):
					kind = r.key[:2]
				}
				seen[kind]++
				switch {
				case !r.hasMax || r.max <= 0:
					t.Errorf("the %s of %s has the limit %d, set: %v, want one above 0 on every read (ADR 0051 §2; ADR 0070)",
						r.verb, r.key, r.max, r.hasMax)
				case want != 0 && r.max != want:
					t.Errorf("the %s of %s has the limit %d, want %d (%s)", r.verb, r.key, r.max, want, ref)
				}
			}
			for _, kind := range []string{configKey, fsinfoKey, "b/", "m/"} {
				if seen[kind] == 0 {
					t.Errorf("nothing of %s was read, and the test needs it (ADR 0070)", kind)
				}
			}
		})
	}
}
