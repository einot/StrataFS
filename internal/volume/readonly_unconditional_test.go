package volume_test

// The part of test 40 of ADR 0067 §13 on a read-only Volume, with
// --allow-unconditional-root: the flag gives a read-only mount no way to write (§8).

import (
	"testing"

	"strata/internal/volume"
)

// TestSwapOfAReadOnlyVolumeWithTheFlag is TestSwapOfAReadOnlyVolume with the flag: Swap is
// ErrInvalid, Settle has nothing to do, and neither sends a request. No 501 is scripted,
// since the fake store reports a script that no request used.
func TestSwapOfAReadOnlyVolumeWithTheFlag(t *testing.T) {
	each(t, readingModes, func(t *testing.T, encrypted bool, how mode) {
		f := newFilesystem(t, encrypted)
		f.put(f.info(5))
		o := f.options(how)
		o.AllowUnconditional = true
		v, err := volume.Open(f.ctx, o)
		if o.Key != nil {
			if err := o.Key.Destroy(); err != nil {
				t.Errorf("Destroy of the key after Open: %v, want nil, since the caller destroys it (ADR 0067 §12)", err)
			}
		}
		if err != nil || v == nil {
			t.Fatalf("a read-only Open with the flag gives a Volume: %v, and the error %v, want one and nil (ADR 0067 §7)", v != nil, err)
		}
		m := &mount{filesystem: f, v: v}
		m.follow(f.stored())
		f.wantLog("a read-only Open with the flag")
		f.store.begin()
		const what = "Swap and Settle of a read-only Volume with the flag"
		m.wantOne("Swap of a read-only Volume with the flag", m.v.Swap(m.ctx, activeRoot(1), 2), volume.ErrInvalid)
		m.wantOne("Settle of a read-only Volume with the flag", m.v.Settle(m.ctx), nil)
		m.wantRequests(what)
		m.wantBase("a read-only Volume with the flag")
		m.wantLog(what)
	})
}
