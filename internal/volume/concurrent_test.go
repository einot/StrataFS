package volume_test

// Test 42 of ADR 0067 §13: the methods of a writable Volume during a Swap, and all at once
// (§12).

import (
	"sync"
	"testing"
	"time"

	"strata/internal/fsinfo"
)

// TestVolumeDuringASwap covers test 42 of ADR 0067 §13: Info, Sealer and RefreshEvery wait
// for no request, and Refresh and Settle wait for the Swap (§12).
func TestVolumeDuringASwap(t *testing.T) {
	type result struct {
		moved bool
		err   error
	}
	each(t, onlyWritable, func(t *testing.T, encrypted bool, _ mode) {
		m := newMount(t, encrypted, nil)
		put := m.putIf()
		held := m.store.holdNext()
		swapped := make(chan error, 1)
		go func() { swapped <- m.v.Swap(m.ctx, activeRoot(1), 2) }()
		held.wait(t)

		var info *fsinfo.Info
		within(t, "Info, Sealer and RefreshEvery during a Swap", func() {
			info = m.v.Info()
			m.v.Sealer()
			m.v.RefreshEvery()
		})
		m.wantInfo("during a Swap", info, m.base)

		// The Swap has its time already, so the read is due once it returned.
		m.clock.move(quarter)
		next := m.store.holdNext()
		var calling sync.WaitGroup
		calling.Add(2)
		refreshed := make(chan result, 1)
		go func() {
			calling.Done()
			moved, err := m.v.Refresh(m.ctx)
			refreshed <- result{moved, err}
		}()
		settled := make(chan error, 1)
		go func() {
			calling.Done()
			settled <- m.v.Settle(m.ctx)
		}()
		calling.Wait()
		select {
		case <-next.arrived:
			t.Error("a Refresh or a Settle sent a request before the Swap returned, want one at a time (ADR 0067 §12)")
		case err := <-settled:
			t.Errorf("Settle = %v before the Swap returned, want it to wait (ADR 0067 §12)", err)
			settled <- err
		case <-time.After(100 * time.Millisecond):
		}
		held.release()
		next.release()

		var swap, settle error
		var refresh result
		within(t, "a Swap, a Refresh and a Settle", func() { swap, refresh, settle = <-swapped, <-refreshed, <-settled })
		if swap != nil {
			t.Errorf("Swap = %v, want nil (ADR 0067 §8)", swap)
		}
		if settle != nil {
			t.Errorf("Settle after the Swap = %v, want nil (ADR 0067 §8)", settle)
		}
		if refresh != (result{}) {
			t.Errorf("Refresh after the Swap = %v, %v, want false, nil (ADR 0067 §9)", refresh.moved, refresh.err)
		}
		m.wantRequests("a Swap and a Refresh", put, reqFsinfo)
		m.follow(m.stored())
		m.wantBase("after a Swap and a Refresh")
		m.wantLog("a Swap and a Refresh")
	})
}

// TestWriterMethodsAtOnce covers test 42 of ADR 0067 §13 for the race detector. No other
// writer is there, so every call succeeds.
func TestWriterMethodsAtOnce(t *testing.T) {
	const (
		workers = 4
		rounds  = 10
	)
	each(t, onlyWritable, func(t *testing.T, encrypted bool, _ mode) {
		m := newMount(t, encrypted, nil)
		var callers sync.WaitGroup
		for w := range workers {
			callers.Add(1)
			go func() {
				defer callers.Done()
				var seen uint64
				for n := range rounds {
					if err := m.v.Swap(m.ctx, activeRoot(byte(w)), uint64(n)); err != nil {
						t.Errorf("Swap beside others = %v, want nil (ADR 0067 §12)", err)
					}
					m.clock.move(quarter)
					if moved, err := m.v.Refresh(m.ctx); moved || err != nil {
						t.Errorf("Refresh beside others = %v, %v, want false, nil (ADR 0067 §9)", moved, err)
					}
					if err := m.v.Settle(m.ctx); err != nil {
						t.Errorf("Settle beside others = %v, want nil (ADR 0067 §8)", err)
					}
					epoch := cloneInfo(m.v.Info()).Epoch
					if epoch <= seen {
						t.Errorf("Info().Epoch after a Swap goes from %d to %d, want it to rise (ADR 0067 §8)", seen, epoch)
					}
					seen = epoch
					m.v.Sealer().Config()
					m.v.RefreshEvery()
				}
			}()
		}
		within(t, "the calls of all methods", callers.Wait)
		if got, want := len(m.sent.all()), workers*rounds; got != want {
			t.Errorf("%d writes were sent, want %d, one for each Swap (ADR 0067 §8)", got, want)
		}
		m.follow(m.stored())
		m.wantBase("after all calls")
		if want := uint64(5 + workers*rounds); m.base.Epoch != want {
			t.Errorf("the last epoch is %d, want %d (ADR 0067 §8)", m.base.Epoch, want)
		}
		m.wantLog("the calls of all methods")
	})
}
