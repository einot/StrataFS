package point

import (
	"context"
	"time"

	"strata/internal/inode"
	"strata/internal/tree"
)

// Store makes points durable. In v0.3 that is the bucket. Points calls Put, Swap, Settle and Refresh
// one at a time, and the other methods at any time.
//
// Its errors decide what becomes of the mount, by the table in §15. A plain error of Swap or Settle halts
// it. A call should return soon after its ctx has ended, since Stop waits for it.
type Store interface {
	// Durable is the last root that is known to be durable, with its counter of change.
	Durable() (root inode.FileRecord, change uint64)

	// Put stores the blocks, 32 at once and in any order (§4, step 4). They come children first. After
	// an error it starts no more, and returns when the running ones have ended.
	Put(ctx context.Context, blocks []tree.Block) (Report, error)

	// Swap makes root durable (§4, step 5). Every block of the root was stored by Put before, or is in
	// an older durable root.
	Swap(ctx context.Context, root inode.FileRecord, change uint64) (Report, error)

	// Settle tries once to end a doubt. nil means that it ended, and Durable says how.
	Settle(ctx context.Context) error

	// Refresh looks for another writer (§9), and reports whether Durable changed.
	Refresh(ctx context.Context) (bool, error)

	// Watch names who hears of what happens without a call. It is called once, after the first Durable
	// and before every method but Durable. Only Close can come without it, if the start has failed.
	Watch(l Listener)

	// Quiet is called when a clean stop begins, and Close at its end. After Close nothing is called.
	Quiet()
	Close(ctx context.Context) error
}

// Report is what B follows (§8).
type Report struct {
	Sent int64         // the bytes of bodies as they were sent, without those that were skipped
	Took time.Duration // how long the call ran
}

// Listener can be called at any time after Watch, and from any goroutine. It does not wait.
type Listener interface {
	// Ended says that nothing more can be stored. The mount becomes Diverged if err matches
	// volume.ErrDiverged, and Halted for every other err. If it has ended already, or cannot write,
	// this does nothing (§10).
	Ended(err error)

	// Space says for how much charge the store has room from now on.
	Space(n int64)
}
