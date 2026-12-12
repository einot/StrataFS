package policy_test

// Clean-room tests for issue #6, "Any local user can mount and claim uid 0",
// written without reading the implementation, from ADR 0043
// (docs/adr/0043-a-claim-to-be-root-is-squashed-unless-the-operator-allows-it.md)
// section 1 (what is squashed), section 2 (EffectiveCaller and Nobody) and
// section 7 (S1).
//
// mkReq and mkChown are policy_test.go's. Helpers of this file's own are
// prefixed rs.

import (
	"reflect"
	"slices"
	"testing"

	"strata/internal/policy"
	"strata/internal/vfs"
)

// rsCase is a claimed caller and the caller it acts as under the squash.
type rsCase struct {
	name    string
	claimed vfs.Caller
	want    vfs.Caller
}

// rsCases is S1's table, made afresh on each call so that no test sees another
// one's slices.
func rsCases() []rsCase {
	const max = 4294967295
	return []rsCase{
		{"root, nil gids", vfs.Caller{UID: 0, GID: 0}, vfs.Caller{UID: 65534, GID: 65534}},
		{"root, empty gids", vfs.Caller{UID: 0, GID: 0, GIDs: []uint32{}},
			vfs.Caller{UID: 65534, GID: 65534, GIDs: []uint32{}}},
		{"root, gid 0 listed", vfs.Caller{UID: 0, GID: 0, GIDs: []uint32{0}},
			vfs.Caller{UID: 65534, GID: 65534, GIDs: []uint32{65534}}},
		{"root, with other groups", vfs.Caller{UID: 0, GID: 0, GIDs: []uint32{0, 20, 12}},
			vfs.Caller{UID: 65534, GID: 65534, GIDs: []uint32{65534, 20, 12}}},
		{"uid 0 in group 20", vfs.Caller{UID: 0, GID: 20, GIDs: []uint32{20, 0, 12}},
			vfs.Caller{UID: 65534, GID: 20, GIDs: []uint32{20, 65534, 12}}},
		{"uid 501 in group 0, listed twice", vfs.Caller{UID: 501, GID: 0, GIDs: []uint32{0, 20, 0}},
			vfs.Caller{UID: 501, GID: 65534, GIDs: []uint32{65534, 20, 65534}}},
		{"an ordinary caller", vfs.Caller{UID: 501, GID: 20, GIDs: []uint32{20, 12}},
			vfs.Caller{UID: 501, GID: 20, GIDs: []uint32{20, 12}}},
		{"an ordinary caller, nil gids", vfs.Caller{UID: 501, GID: 20}, vfs.Caller{UID: 501, GID: 20}},
		{"nobody", vfs.Caller{UID: 65534, GID: 65534}, vfs.Caller{UID: 65534, GID: 65534}},
		{"the largest ids", vfs.Caller{UID: max, GID: max, GIDs: []uint32{max}},
			vfs.Caller{UID: max, GID: max, GIDs: []uint32{max}}},
	}
}

// TestEffectiveCallerSquashesEveryZeroID covers S1 (ADR 0043 sections 1, 2 and
// 7): without allowRoot each of UID, GID and the elements of GIDs that is 0
// becomes 65534, every other id is unchanged, GIDs keeps its length and order,
// and nil stays nil.
func TestEffectiveCallerSquashesEveryZeroID(t *testing.T) {
	if policy.Nobody != 65534 {
		t.Errorf("Nobody = %d, want 65534 (ADR 0043 section 2)", policy.Nobody)
	}
	for _, tc := range rsCases() {
		got := policy.EffectiveCaller(tc.claimed, false)
		if got.UID != tc.want.UID || got.GID != tc.want.GID || !slices.Equal(got.GIDs, tc.want.GIDs) {
			t.Errorf("%s: EffectiveCaller(%+v, false) = %+v, want %+v: each id that is 0 becomes 65534, every other "+
				"id is kept, and GIDs keeps its length and order (ADR 0043 sections 1 and 2)", tc.name, tc.claimed, got,
				tc.want)
		}
		if tc.claimed.GIDs == nil && got.GIDs != nil {
			t.Errorf("%s: EffectiveCaller(%+v, false).GIDs = %#v, want nil: nil stays nil (ADR 0043 section 2)",
				tc.name, tc.claimed, got.GIDs)
		}
	}
}

// TestEffectiveCallerAllowRootChangesNothing covers S1 (ADR 0043 section 2):
// with allowRoot the claimed caller is returned as it is.
func TestEffectiveCallerAllowRootChangesNothing(t *testing.T) {
	want := rsCases()
	for i, tc := range rsCases() {
		got := policy.EffectiveCaller(tc.claimed, true)
		if !reflect.DeepEqual(got, want[i].claimed) {
			t.Errorf("%s: EffectiveCaller(%#v, true) = %#v, want it unchanged (ADR 0043 section 2)", tc.name,
				want[i].claimed, got)
		}
	}
}

// TestEffectiveCallerLeavesItsArgumentAlone covers S1 (ADR 0043 section 2): a
// squash never writes to claimed.GIDs, nor to the spare capacity behind it.
func TestEffectiveCallerLeavesItsArgumentAlone(t *testing.T) {
	backing := []uint32{0, 20, 0, 0, 99}
	before := slices.Clone(backing)
	claimed := vfs.Caller{UID: 0, GID: 0, GIDs: backing[:3]}

	got := policy.EffectiveCaller(claimed, false)
	if want := []uint32{65534, 20, 65534}; !slices.Equal(got.GIDs, want) {
		t.Errorf("EffectiveCaller(%+v, false).GIDs = %v, want %v (ADR 0043 section 1)", claimed, got.GIDs, want)
	}
	if !slices.Equal(backing, before) {
		t.Errorf("after EffectiveCaller, the array behind the claimed GIDs holds %v, want %v: it never writes to "+
			"claimed.GIDs (ADR 0043 section 2)", backing, before)
	}
}

// rsSink keeps a result reachable, so that the compiler cannot keep an
// allocation made for it on the stack.
var rsSink vfs.Caller

// TestEffectiveCallerAllocatesNothingWithoutAZeroGID covers S1 (ADR 0043
// section 2): EffectiveCaller allocates only if an element of GIDs is 0.
func TestEffectiveCallerAllocatesNothingWithoutAZeroGID(t *testing.T) {
	for _, c := range []vfs.Caller{
		{UID: 501, GID: 20, GIDs: []uint32{20, 12}},
		{UID: 0, GID: 0, GIDs: []uint32{20, 12}},
	} {
		n := testing.AllocsPerRun(100, func() { rsSink = policy.EffectiveCaller(c, false) })
		if n != 0 {
			t.Errorf("EffectiveCaller(%+v, false) allocates %v times a call, want 0: no element of GIDs is 0 (ADR 0043 "+
				"section 2)", c, n)
		}
	}
}

// TestASquashedRootHasNoRootRights covers S1 (ADR 0043 sections 1 and 2)
// against Unix(), to which uid 0 is still root: a claim to be root, squashed,
// is refused what the mode does not give others and what only an owner may do,
// and honoured it is refused none of it.
func TestASquashedRootHasNoRootRights(t *testing.T) {
	claimed := vfs.Caller{UID: 0, GID: 0, GIDs: []uint32{0}}
	o := policy.Object{Type: vfs.TypeReg, Mode: 0o600, UID: 501, GID: 20}
	u := policy.Unix()
	for _, tc := range []struct {
		name string
		req  func(vfs.Caller) policy.Request
		want error
	}{
		{"OpRead", func(c vfs.Caller) policy.Request { return mkReq(policy.OpRead, c, o) }, vfs.ErrAcces},
		{"OpWrite", func(c vfs.Caller) policy.Request { return mkReq(policy.OpWrite, c, o) }, vfs.ErrAcces},
		{"OpChmod", func(c vfs.Caller) policy.Request { return mkReq(policy.OpChmod, c, o) }, vfs.ErrPerm},
		{"OpChown to 502", func(c vfs.Caller) policy.Request { return mkChown(c, o, 502) }, vfs.ErrPerm},
	} {
		if err := u.Check(tc.req(policy.EffectiveCaller(claimed, false))); err != tc.want {
			t.Errorf("%s of 501's file of mode 0o600, by a squashed root = %v, want %v: it acts as nobody (ADR 0043 "+
				"section 1)", tc.name, err, tc.want)
		}
		if err := u.Check(tc.req(policy.EffectiveCaller(claimed, true))); err != nil {
			t.Errorf("%s of 501's file of mode 0o600, by a root allowed = %v, want nil: uid 0 is still root to "+
				"policy.Unix (ADR 0043 section 2)", tc.name, err)
		}
	}
}
