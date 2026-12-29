package block

// Clean-room tests of the Layer: its options, its names, what it checks, and its errors.
// They are written from ADR 0063 §2 to §4, §7, §9, §10, §12, §13, §15, §16 and §18 to §20,
// and from ADR 0062 §3, §13 and §14, without reading the code.
//
// Of the properties of ADR 0063 §15, this file covers:
//   - 53: the options and their defaults;
//   - 1 to 4, the half of Name, Fetch and Prefetch;
//   - 3, the half of Store too: the key and the body of a PUT equal G4, G5 and G6;
//   - 5 to 10, 47 and 50: what is verified, the table of errors, and the kinds.
//
// It also covers property 25 of ADR 0073 §16, a body with a block version that strata does not
// know, and the half of property 10 that the layer sees, a body of the other known version.
//
// layer_flight_test.go covers the rest of what P6 shows. layer_store_test.go,
// layer_join_test.go and layer_stats_test.go cover what P7 shows.

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"testing"

	"strata/internal/seal"
	"strata/internal/store"
)

// L1.
func TestLayerOptionsResolved(t *testing.T) {
	const what = "§2, §13, §15 property 53"
	layerTestEach(t, func(t *testing.T, s seal.Sealer) {
		calls := &layerTestCalls{}
		objects := &layerTestStore{t: t, calls: calls, replies: make(map[string]layerTestReply)}
		tier := &layerTestTier{calls: calls, entries: make(map[Ref]layerTestReply)}

		// numbers returns the numbers of o in one comparable value.
		numbers := func(o Options) [7]int64 {
			return [7]int64{
				o.CacheBytes, int64(o.Fetches), int64(o.Uploads), o.FetchBytes, o.UploadBytes,
				int64(o.KnownEntries), int64(o.SuspectEntries),
			}
		}

		t.Run("defaults", func(t *testing.T) {
			got, err := Options{Objects: objects, Sealer: s}.resolved()
			if err != nil {
				t.Fatalf("ADR 0063 %s: resolved gives the error %v", what, err)
			}
			want := [7]int64{0, 32, 32, 256 << 20, 256 << 20, 1 << 18, 1 << 16}
			if numbers(got) != want {
				t.Errorf("ADR 0063 %s: the resolved numbers are %v, want %v", what, numbers(got), want)
			}
			if got.Objects != Objects(objects) || got.Sealer == nil || got.Tier != nil || got.HeadData || got.HeadMeta {
				t.Errorf("ADR 0063 %s: resolved changed a field that is no number: %+v", what, got)
			}
		})
		t.Run("set values stay", func(t *testing.T) {
			log := slog.New(&schedTestHandler{log: &schedTestLog{}})
			o := Options{Objects: objects, Sealer: s, Log: log, Tier: tier, HeadData: true, HeadMeta: true}
			o.CacheBytes, o.Fetches, o.Uploads, o.FetchBytes, o.UploadBytes = 1, 2, 3, 4, 5
			o.KnownEntries, o.SuspectEntries = 6, 7
			got, err := o.resolved()
			if err != nil {
				t.Fatalf("ADR 0063 %s: resolved gives the error %v", what, err)
			}
			if want := [7]int64{1, 2, 3, 4, 5, 6, 7}; numbers(got) != want {
				t.Errorf("ADR 0063 %s: the resolved numbers are %v, want %v", what, numbers(got), want)
			}
			if got.Objects != Objects(objects) || got.Sealer == nil || got.Log != log || got.Tier != Tier(tier) || !got.HeadData || !got.HeadMeta {
				t.Errorf("ADR 0063 %s: resolved changed a field that was set: %+v", what, got)
			}
		})

		refusals := []struct {
			field  string
			change func(o *Options)
		}{
			{"Objects", func(o *Options) { o.Objects = nil }},
			{"Sealer", func(o *Options) { o.Sealer = nil }},
			{"CacheBytes", func(o *Options) { o.CacheBytes = -1 }},
			{"Fetches", func(o *Options) { o.Fetches = -1 }},
			{"Uploads", func(o *Options) { o.Uploads = -1 }},
			{"FetchBytes", func(o *Options) { o.FetchBytes = -1 }},
			{"UploadBytes", func(o *Options) { o.UploadBytes = -1 }},
			{"KnownEntries", func(o *Options) { o.KnownEntries = -1 }},
			{"SuspectEntries", func(o *Options) { o.SuspectEntries = -1 }},
		}
		for _, c := range refusals {
			t.Run("refused/"+c.field, func(t *testing.T) {
				o := Options{Objects: objects, Sealer: s, CacheBytes: 1000}
				c.change(&o)

				got, err := o.resolved()
				if err == nil || !strings.Contains(err.Error(), c.field) {
					t.Errorf("ADR 0063 %s: resolved gives the error %v, want one that names %s", what, err, c.field)
				}
				if numbers(got) != [7]int64{} || got.Objects != nil || got.Sealer != nil {
					t.Errorf("ADR 0063 §20: resolved gives %+v beside its error, want zero Options", got)
				}

				l, err := New(o)
				if err == nil || !strings.Contains(err.Error(), c.field) {
					t.Errorf("ADR 0063 %s: New gives the error %v, want one that names %s", what, err, c.field)
				}
				if l != nil {
					t.Errorf("ADR 0063 %s: New gives a layer beside its error", what)
					l.Close()
				}
			})
		}
		t.Run("New makes no request", func(t *testing.T) {
			l, err := New(Options{Objects: objects, Sealer: s, Tier: tier})
			if err != nil {
				t.Fatalf("ADR 0063 %s: New gives the error %v", what, err)
			}
			defer l.Close()
			if n := calls.count(); n != 0 {
				t.Errorf("ADR 0063 %s: New made %d calls of the store or the tier, want none", what, n)
			}
		})
	})
}

// L2.
func TestLayerEachNumberArrives(t *testing.T) {
	const what = "§2, §15 property 53"
	layerTestEach(t, func(t *testing.T, s seal.Sealer) {
		t.Run("CacheBytes", func(t *testing.T) {
			h := layerTestNew(t, s, func(_ *layerTest, o *Options) { o.CacheBytes = 1000 })
			fits, tooLarge := testRef(seal.KindData, 1), testRef(seal.KindData, 2)
			h.l.cache.put(fits, plaintext(fits, 744))
			wantPresent(t, h.l.cache, fits, 744)
			h.l.cache.put(tooLarge, plaintext(tooLarge, 745))
			wantAbsent(t, h.l.cache, tooLarge)
			wantBytes(t, h.l.cache, 1000, 0)
		})
		t.Run("KnownEntries and SuspectEntries", func(t *testing.T) {
			h := layerTestNew(t, s, func(_ *layerTest, o *Options) { o.KnownEntries, o.SuspectEntries = 4, 2 })
			for _, r := range testRefs(seal.KindData, 1, 5) {
				mustFire(t, h.l.knowledge, r, blockStored)
			}
			wantCounts(t, h.l.knowledge, 4, 0, 0)
			for _, r := range testRefs(seal.KindData, 11, 3) {
				mustFire(t, h.l.knowledge, r, blockVerifyFailed)
			}
			wantCounts(t, h.l.knowledge, 4, 2, 1)
		})

		waits := func(h *layerTest) {
			h.t.Helper()
			h.until(what+": the next upload waits", func() bool {
				_, uploads := h.l.scheduler.counts()
				return uploads.WaitingDemand == 1
			})
		}
		t.Run("Uploads", func(t *testing.T) {
			h := layerTestNew(t, s, func(_ *layerTest, o *Options) { o.Uploads = 2 })
			first, second := h.goAcquire(1), h.goAcquire(1)
			h.wantSlot(what, first)
			h.wantSlot(what, second)
			third := h.goAcquire(1)
			waits(h)
			first.release()
			h.wantSlot(what, third)
		})
		t.Run("UploadBytes", func(t *testing.T) {
			h := layerTestNew(t, s, func(_ *layerTest, o *Options) { o.UploadBytes = 10 })
			first := h.goAcquire(6)
			h.wantSlot(what, first)
			second := h.goAcquire(6)
			waits(h)
			first.release()
			h.wantSlot(what, second)
		})

		// limited checks that running held GETs run, and that one Fetch more waits.
		limited := func(t *testing.T, running int, change func(o *Options)) {
			t.Helper()
			h := layerTestNew(t, s, func(_ *layerTest, o *Options) { change(o) })
			blocks := layerTestMakeAll(t, s, seal.KindData, running+1, 100)
			var gates []*layerTestGate
			var calls []*layerTestFetch
			for _, b := range blocks {
				gates = append(gates, h.hold(b))
			}
			for i, b := range blocks[:running] {
				calls = append(calls, h.goFetch(h.ctx, b.ref))
				h.entered(gates[i], what)
			}
			calls = append(calls, h.goFetch(h.ctx, blocks[running].ref))
			h.untilFetches(what+": the last Fetch waits", func(c poolCounts) bool { return c.WaitingDemand == 1 })
			if got := h.fetches(); got.Running != running {
				t.Errorf("ADR 0063 %s: %d fetches run, want %d", what, got.Running, running)
			}
			if got := h.calls.count(); got != running {
				t.Errorf("ADR 0063 %s: the store got %d calls, want %d", what, got, running)
			}
			for _, g := range gates {
				g.open()
			}
			for i, b := range blocks {
				h.within(calls[i].done, what+": each Fetch returns")
				h.wantBlock(what, calls[i].data, calls[i].err, b)
			}
		}
		t.Run("Fetches", func(t *testing.T) {
			limited(t, 3, func(o *Options) { o.Fetches = 3 })
		})
		t.Run("FetchBytes", func(t *testing.T) {
			need := 2 * layerTestMaxBody(s, seal.KindData)
			limited(t, 2, func(o *Options) { o.FetchBytes = 2 * need })
		})
		t.Run("waiting prefetches", func(t *testing.T) {
			h := layerTestNew(t, s, func(_ *layerTest, o *Options) { o.Fetches = 2 })
			first := layerTestMake(t, s, seal.KindData, 1, 100)
			g := h.hold(first)
			h.prefetch(what, h.ctx, first.ref, true)
			h.entered(g, what)
			for _, r := range testRefs(seal.KindData, 1000, 256) {
				h.prefetch(what, h.ctx, r, true)
			}
			h.prefetch(what+", the 257th that waits", h.ctx, testRef(seal.KindData, 2000), false)
			if got := h.fetches(); got.WaitingPrefetch != 256 {
				t.Errorf("ADR 0063 %s: %d prefetches wait, want 256", what, got.WaitingPrefetch)
			}
		})
		t.Run("all 0", func(t *testing.T) {
			h := layerTestNew(t, s, func(h *layerTest, o *Options) { *o = Options{Objects: h.store, Sealer: h.s} })
			r := testRef(seal.KindData, 1)
			data, err := h.fetch(what, r)
			h.wantError(what, r, data, err, ErrMissing, store.ErrNotFound)
			wantCounts(t, h.l.knowledge, 0, 1, 0)
			h.wantState(what+", the first failure does not overflow", testRef(seal.KindData, 2), blockUnknown)
		})
	})
}

// L3.
func TestLayerName(t *testing.T) {
	const what = "§2, §15 property 4"
	layerTestEach(t, func(t *testing.T, s seal.Sealer) {
		h := layerTestNew(t, s, layerTestWithTier)
		wantInvalid := func(t *testing.T, r Ref, err error) {
			t.Helper()
			var e *Error
			if !errors.Is(err, ErrInvalid) || errors.As(err, &e) {
				t.Errorf("ADR 0063 %s: Name gives the error %v, want one that matches ErrInvalid and is no *Error", what, err)
			}
			if r != (Ref{}) {
				t.Errorf("ADR 0063 %s: Name gives %+v beside its error, want a zero Ref", what, r)
			}
		}
		for _, k := range allKinds {
			t.Run(k.name, func(t *testing.T) {
				limit := layerTestLimit(k.kind)
				for _, n := range []int{0, 1, 15, 16, 17, limit} {
					p := plaintext(testRef(k.kind, 1), n)
					want, err := s.Name(k.kind, p)
					if err != nil {
						t.Fatalf("ADR 0062 §13: Name of the sealer gives the error %v", err)
					}
					got, err := h.l.Name(k.kind, p)
					if err != nil || got != (Ref{Kind: k.kind, Name: want}) {
						t.Errorf("ADR 0063 §2: Name of %d bytes = %+v, %v, want the name of the sealer, %x", n, got, err, want)
					}
				}
				// A body has some bytes more, and they are no room for plaintext.
				for i := 1; i <= layerTestOver(s); i++ {
					r, err := h.l.Name(k.kind, make([]byte, limit+i))
					wantInvalid(t, r, err)
				}
			})
		}
		t.Run("invalid kinds", func(t *testing.T) {
			for _, k := range []seal.Kind{0, 5, 255} {
				r, err := h.l.Name(k, []byte("strata"))
				wantInvalid(t, r, err)
			}
		})
		t.Run("the sealer fails", func(t *testing.T) {
			own := errors.New("the sealer cannot name this")
			failing := &layerTestSealer{Sealer: s, name: func(seal.Kind, []byte) (seal.Name, error) { return seal.Name{}, own }}
			h := layerTestNew(t, failing, nil)
			r, err := h.l.Name(seal.KindData, []byte("strata"))
			if err != own || r != (Ref{}) {
				t.Errorf("ADR 0063 §2: Name = %+v, %v, want a zero Ref and the error of the sealer as it is", r, err)
			}
			r, err = h.l.Name(0, []byte("strata"))
			wantInvalid(t, r, err)
		})
		t.Run("after Close", func(t *testing.T) {
			h.within(schedTestDone(h.l.Close), "§12: Close returns")
			p := []byte("strata")
			want, err := s.Name(seal.KindDirent, p)
			if err != nil {
				t.Fatalf("ADR 0062 §13: Name of the sealer gives the error %v", err)
			}
			got, err := h.l.Name(seal.KindDirent, p)
			if err != nil || got != (Ref{Kind: seal.KindDirent, Name: want}) {
				t.Errorf("ADR 0063 §2, §12: Name on a closed layer = %+v, %v, want the name", got, err)
			}
		})
		if n := h.calls.count(); n != 0 {
			t.Errorf("ADR 0063 %s: Name made %d calls of the store or the tier, want none", what, n)
		}
	})
}

// layerTestInvalidRefs are the Refs that no block has.
func layerTestInvalidRefs() []Ref {
	good := testRef(seal.KindData, 1)
	return []Ref{
		{Kind: seal.KindData},
		{Kind: seal.KindDirent},
		{Kind: 0, Name: good.Name},
		{Kind: 5, Name: good.Name},
		{Kind: 255, Name: good.Name},
	}
}

// L4.
func TestLayerRefusesAnInvalidRef(t *testing.T) {
	const what = "§2, §15 property 4"
	layerTestEach(t, func(t *testing.T, s seal.Sealer) {
		for i, r := range layerTestInvalidRefs() {
			t.Run(fmt.Sprintf("%d %v", i, r.Kind), func(t *testing.T) {
				h := layerTestNew(t, s, layerTestWithTier)
				data, err := h.fetch(what, r)
				h.wantError(what, r, data, err, ErrInvalid)
				h.prefetch(what, h.ctx, r, false)
				h.idle(what)
				h.wantCalls(what+", no request", 0, r)
				h.wantRecords(what)
				wantCounts(t, h.l.knowledge, 0, 0, 0)
			})
		}
	})
}

// L5.
func TestLayerRoundTrip(t *testing.T) {
	const what = "§3, §4, §15 properties 1 and 2"
	layerTestEach(t, func(t *testing.T, s seal.Sealer) {
		for _, k := range allKinds {
			for _, n := range []int{0, 1, 15, 16, 17, layerTestLimit(k.kind)} {
				t.Run(fmt.Sprintf("%s/%d", k.name, n), func(t *testing.T) {
					h := layerTestNew(t, s, nil)
					b := layerTestMake(t, s, k.kind, 1, n)
					key := k.prefix + hex.EncodeToString(b.ref.Name[:])
					h.store.set(key, layerTestReply{body: b.body})
					h.fetchBlock(what, b)
					calls := h.wantCalls(what, 0, b.ref, layerTestGet)
					if calls[0].key != key {
						t.Errorf("ADR 0063 %s: the GET asks for %q, want %q", what, calls[0].key, key)
					}
					h.wantState("§7, Verified", b.ref, blockKnown)
					h.wantRecords(what)
				})
			}
		}
	})
}

// The golden vectors of ADR 0062 §14, each copied from its line.
const (
	layerTestG2 = "7374726174612066696c6573797374656d20636f6e66696775726174696f6e0a666f726d617420330a656e6372797074696f6e206165732d3235362d67636d0a636f6d7072657373696f6e206e6f6e650a6d61782d6368756e6b20313034383537360a696420613061316132613361346135613661376138613961616162616361646165616662306231623262336234623562366237623862396261626262636264626562660a636865636b20363532346237376134376434353835613033626330633433386539653437323533623861623065636665633966306562353239663137633835636434616531300a"
	layerTestG3 = "7374726174612066696c6573797374656d20636f6e66696775726174696f6e0a666f726d617420330a656e6372797074696f6e206e6f6e650a636f6d7072657373696f6e206e6f6e650a6d61782d6368756e6b20313034383537360a696420613061316132613361346135613661376138613961616162616361646165616662306231623262336234623562366237623862396261626262636264626562660a636865636b20356638313930653539623235386236663038626464626530646133376265323132636334396430303439656364316363353761633737623639643638383230330a"
)

// layerTestG4 holds the names and the bodies of G4. Each body begins with its block version, 1.
var layerTestG4 = []struct {
	kind         seal.Kind
	plain        string
	name, stored string
}{
	{seal.KindData, "", "855d1428821aa7f391b913e9aa2a702757eec9a796d2060857de0e9a13825e75", "0104687e769001504480f2d4e733965caa"},
	{seal.KindIndirect, "", "62ae79c317cdb081281ffe89007097cbeca0ecbff6e29da36bf8867a4ac32c6e", "01cfc616b69dc759a536a08aed87051b03"},
	{seal.KindInodeFile, "", "553e34861e0edc5263d173834e478ecff9e20227a180da9d622d4eb92c78efef", "01df9b5360e2d1fe0d3003a93d8525052e"},
	{seal.KindDirent, "", "f07c165e05800f6ad1d30d35db602d7b662bbce8757d19ca7b8c05911d6c839d", "01d4f817a4656feb57380dc932755cf057"},
	{seal.KindData, "strata", "793816da5bfd2537f747497b8c38a150624c0ae0ed7f20b04a2b600af4fc90dd", "0183e2fa429aa4d01899b602fb2d5be8b91cc9ab6b7c7e"},
	{seal.KindIndirect, "strata", "db07249d2b12948e11992ed9750f48e9d9e79a8877ba4a18fdbd87134512e98e", "01e6444cc8972c64862975ded5eaa49b75aafd4f117a05"},
	{seal.KindInodeFile, "strata", "de2be2d1cf403f6a62fa4efc97df384445071915cb10e3f424a43c233f447191", "01ecc9e99d2cab2ef851f7b06c2e8d9a948470da380c18"},
	{seal.KindDirent, "strata", "302646e7de74ef90b3519f85191d9ab8f65ac1aaa5caf845c7afbfa7a20ae840", "01f62a569893f65882c6cc19d3f6bbb771a16403fe0a94"},
}

func layerTestHex(t *testing.T, s string) []byte {
	t.Helper()
	b, err := hex.DecodeString(s)
	if err != nil {
		t.Fatalf("the test holds a value that is not hexadecimal: %v", err)
	}
	return b
}

// layerTestGoldenRef is the Ref of a golden name.
func layerTestGoldenRef(t *testing.T, k seal.Kind, name string) Ref {
	t.Helper()
	r := Ref{Kind: k}
	if n := copy(r.Name[:], layerTestHex(t, name)); n != len(r.Name) || len(name) != 2*n {
		t.Fatalf("the test holds a name of %d digits, want 64", len(name))
	}
	return r
}

// layerTestPat is pat(n) of ADR 0062 §14.
func layerTestPat(n int) []byte {
	b := make([]byte, n)
	for i := range b {
		b[i] = byte(i % 251)
	}
	return b
}

// L6.
func TestLayerGoldenVectors(t *testing.T) {
	const what = "§15 property 3, ADR 0062 §14"

	// golden checks the name that the layer gives, fetches the stored body, and stores the
	// plaintext through a layer over an empty bucket.
	golden := func(t *testing.T, s seal.Sealer, b layerTestBlock) {
		t.Helper()
		h := layerTestNew(t, s, nil)
		if got, err := h.l.Name(b.ref.Kind, b.plain); err != nil || got != b.ref {
			t.Errorf("ADR 0063 %s: Name = %+v, %v, want the golden name %x", what, got, err, b.ref.Name)
		}
		h.store.serve(b)
		h.fetchBlock(what, b)
		h.wantCalls(what, 0, b.ref, layerTestGet)

		up := layerTestNew(t, s, nil)
		up.uploadBlock(what, b)
		if put := up.wantCalls(what, 0, b.ref, layerTestPut)[0]; !bytes.Equal(put.body, b.body) {
			t.Errorf("ADR 0063 %s: Store puts a body of %d bytes that is not the golden one of %d bytes", what, len(put.body), len(b.body))
		}
	}

	t.Run("G4", func(t *testing.T) {
		s := layerTestUnlockKeyed(t, layerTestHex(t, layerTestG2))
		for _, v := range layerTestG4 {
			t.Run(fmt.Sprintf("%v/%d", v.kind, len(v.plain)), func(t *testing.T) {
				golden(t, s, layerTestBlock{
					ref:   layerTestGoldenRef(t, v.kind, v.name),
					plain: []byte(v.plain),
					body:  layerTestHex(t, v.stored),
				})
			})
		}
	})
	t.Run("G5", func(t *testing.T) {
		s := layerTestUnlockKeyed(t, layerTestHex(t, layerTestG2))
		for _, v := range []struct {
			kind      seal.Kind
			n         int
			name, sum string
		}{
			{seal.KindIndirect, 65536, "f34b875001bd9a9c98d9214005f702456f97763a9e30b36710b6b447377e8caa", "daed474ab533b3fb092fa3a4008cb06bd764cc340b499b39cc9b44c59d9130db"},
			{seal.KindData, 1048576, "17b6b7760ca914d223bb6700b92d6bc7aa387893de00225de9eeeb51f5317860", "29a90379633c80fa3429c44aaf8b9ace40c3e0ea78824c273703c8a07ef1c9e5"},
		} {
			t.Run(v.kind.String(), func(t *testing.T) {
				b := layerTestSeal(t, s, v.kind, layerTestPat(v.n))
				if b.body[0] != 1 {
					t.Errorf("ADR 0063 %s: the body begins with %d, want the block version 1", what, b.body[0])
				}
				if sum := sha256.Sum256(b.body[1:]); hex.EncodeToString(sum[:]) != v.sum {
					t.Errorf("ADR 0063 %s: the SHA-256 of what follows the version byte is %x, want %s", what, sum, v.sum)
				}
				b.ref = layerTestGoldenRef(t, v.kind, v.name)
				golden(t, s, b)
			})
		}
	})
	t.Run("G6", func(t *testing.T) {
		s := layerTestUnlockPlain(t, layerTestHex(t, layerTestG3))
		meta := []seal.Kind{seal.KindIndirect, seal.KindInodeFile, seal.KindDirent}
		every := append([]seal.Kind{seal.KindData}, meta...)
		for _, v := range []struct {
			plain []byte
			name  string
			kinds []seal.Kind
		}{
			{nil, "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855", every},
			{[]byte("strata"), "82ba7e1f6f4171d3648bb4f785ca31992efe32df6e024acb5bccd297feb2f263", every},
			{layerTestPat(65536), "4b640d85ab3ba30fd02c9fc9db4a8928f416322ad27022ea58a65aaee68a4df2", every},
			{layerTestPat(1048576), "631b84027d6b9e52b539c4e8373622d23032dfadc64d60af87339c9037e4f769", []seal.Kind{seal.KindData}},
		} {
			for _, k := range v.kinds {
				t.Run(fmt.Sprintf("%v/%d", k, len(v.plain)), func(t *testing.T) {
					body := append([]byte{0}, v.plain...)
					golden(t, s, layerTestBlock{ref: layerTestGoldenRef(t, k, v.name), plain: v.plain, body: body})
				})
			}
		}
	})
}

// wantDamaged fetches r, whose object in the fake store is damaged, and checks what follows.
func (h *layerTest) wantDamaged(what string, r Ref) {
	h.t.Helper()
	first := h.calls.count()
	data, err := h.fetch(what, r)
	h.wantError(what, r, data, err, ErrDamaged, seal.ErrCorrupt)
	h.wantCalls(what+", each Fetch asks again", first, r, layerTestGet)
	h.wantNotCached(what, r)
	h.wantState(what, r, blockSuspect)
}

// L7.
func TestLayerRefusesAChangedByte(t *testing.T) {
	const what = "§4, §15 properties 5 and 10"
	layerTestEach(t, func(t *testing.T, s seal.Sealer) {
		lengths := []int{0, 1, 64}
		if s.Config().Encrypted {
			lengths = []int{0, 1, 48}
		}
		// try changes each of the bytes of the body of b in turn.
		try := func(t *testing.T, b layerTestBlock, places []int) {
			t.Helper()
			h := layerTestNew(t, s, nil)
			for _, i := range places {
				h.store.set(b.ref.Key(), layerTestReply{body: layerTestFlip(b.body, i)})
				h.wantDamaged(fmt.Sprintf("%s, byte %d of %d is changed", what, i, len(b.body)), b.ref)
				if t.Failed() {
					return
				}
			}
			h.store.serve(b)
			h.fetchBlock(what+", the right body is back", b)
		}
		for _, k := range []seal.Kind{seal.KindData, seal.KindDirent} {
			for _, n := range lengths {
				b := layerTestMake(t, s, k, 1, n)
				t.Run(fmt.Sprintf("%v/every byte of %d", k, len(b.body)), func(t *testing.T) {
					places := make([]int, len(b.body))
					for i := range places {
						places[i] = i
					}
					try(t, b, places)
				})
			}
			b := layerTestMake(t, s, k, 1, layerTestLimit(k))
			t.Run(fmt.Sprintf("%v/three bytes of %d", k, len(b.body)), func(t *testing.T) {
				try(t, b, []int{0, len(b.body) / 2, len(b.body) - 1})
			})
		}
	})
}

// L8.
func TestLayerRefusesAWrongLength(t *testing.T) {
	const what = "§4, §5, §15 property 6"
	layerTestEach(t, func(t *testing.T, s seal.Sealer) {
		for _, k := range allKinds {
			t.Run(k.name, func(t *testing.T) {
				short := layerTestMake(t, s, k.kind, 1, 100)
				full := layerTestMake(t, s, k.kind, 2, layerTestLimit(k.kind))
				if got, want := int64(len(full.body)), layerTestMaxBody(s, k.kind); got != want {
					t.Fatalf("ADR 0063 §3: a full block has a body of %d bytes, want %d", got, want)
				}
				for _, c := range []struct {
					name     string
					ref      Ref
					reply    layerTestReply
					tooLarge bool
				}{
					{"one byte is cut", short.ref, layerTestReply{body: short.body[:len(short.body)-1]}, false},
					{"one byte of a full block is cut", full.ref, layerTestReply{body: full.body[:len(full.body)-1]}, false},
					{"nothing is left", short.ref, layerTestReply{}, false},
					{"one byte more", short.ref, layerTestReply{body: layerTestLonger(short.body)}, false},
					{"one byte over the limit", full.ref, layerTestReply{body: layerTestLonger(full.body)}, true},
					{"one byte over a limit that the store ignores", full.ref, layerTestReply{body: layerTestLonger(full.body), noLimit: true}, false},
				} {
					t.Run(c.name, func(t *testing.T) {
						h := layerTestNew(t, s, nil)
						h.store.set(c.ref.Key(), c.reply)
						data, err := h.fetch(what, c.ref)
						if c.tooLarge {
							h.wantError(what, c.ref, data, err, ErrDamaged)
						} else {
							h.wantError(what, c.ref, data, err, ErrDamaged, seal.ErrCorrupt)
						}
						if got := layerTestTooLarge(err); got != c.tooLarge {
							t.Errorf("ADR 0063 %s: the error %v holds a *store.TooLargeError: %v, want %v", what, err, got, c.tooLarge)
						}
						h.wantState(what, c.ref, blockSuspect)
						h.wantNotCached(what, c.ref)

						get := h.wantCalls(what, 0, c.ref, layerTestGet)[0]
						if want := layerTestMaxBody(s, k.kind); !get.limited || get.limit != want {
							t.Errorf("ADR 0063 %s: the GET has the limit %d (set: %v), want exactly %d", what, get.limit, get.limited, want)
						}
					})
				}
			})
		}
	})
}

// L9, the rows of the store.
func TestLayerTellsFailuresApart(t *testing.T) {
	const what = "§2, the table of errors, §15 property 7"
	refused := errors.New("the store answers 503")
	late := fmt.Errorf("the store gave up after its tries: %w", context.DeadlineExceeded)

	layerTestEach(t, func(t *testing.T, s seal.Sealer) {
		b := layerTestMake(t, s, seal.KindData, 1, layerTestLimit(seal.KindData))
		for _, c := range []struct {
			name     string
			reply    layerTestReply
			want     []error
			tooLarge bool
			record   string // "" for a failure that says nothing about the block
		}{
			{"missing", layerTestReply{err: layerTestNotFound()}, []error{ErrMissing, store.ErrNotFound}, false, layerTestMsgMissing},
			{"damaged", layerTestReply{body: layerTestFlip(b.body, 7)}, []error{ErrDamaged, seal.ErrCorrupt}, false, layerTestMsgDamaged},
			{"too long", layerTestReply{body: layerTestLonger(b.body)}, []error{ErrDamaged}, true, layerTestMsgDamaged},
			{"the store fails", layerTestReply{err: refused}, []error{refused}, false, ""},
			{"the store's own deadline", layerTestReply{err: late}, []error{late, context.DeadlineExceeded}, false, ""},
		} {
			for _, from := range []blockState{blockUnknown, blockKnown} {
				t.Run(fmt.Sprintf("%s/from %v", c.name, from), func(t *testing.T) {
					h := layerTestNew(t, s, nil)
					if from == blockKnown {
						mustFire(t, h.l.knowledge, b.ref, blockVerified)
					}
					h.store.set(b.ref.Key(), c.reply)
					data, err := h.fetch(what, b.ref)
					h.wantError(what, b.ref, data, err, c.want...)
					if got := layerTestTooLarge(err); got != c.tooLarge {
						t.Errorf("ADR 0063 %s: the error %v holds a *store.TooLargeError: %v, want %v", what, err, got, c.tooLarge)
					}
					h.wantNotCached(what, b.ref)
					if c.record == "" {
						h.wantState(what+", no event", b.ref, from)
						h.wantRecords(what + ", §10, a store failure has no record")
						return
					}
					h.wantState(what, b.ref, blockSuspect)
					record := layerTestLogged(c.record, b.ref)
					if c.tooLarge {
						record = layerTestLoggedTooLong(s, b.ref)
					}
					h.wantRecords(what, record)
				})
			}
		}
	})
}

// L9, the values of a record for each kind.
func TestLayerARecordNamesTheBlockAndTheCause(t *testing.T) {
	const what = "§10, the keys of a record"
	layerTestEach(t, func(t *testing.T, s seal.Sealer) {
		for _, k := range allKinds {
			b := layerTestMake(t, s, k.kind, 1, layerTestLimit(k.kind))
			damaged := layerTestReply{body: layerTestFlip(b.body, 0)}
			for _, c := range []struct {
				name   string
				tier   layerTestReply
				reply  layerTestReply
				record layerTestRecord
			}{
				{"missing", layerTestReply{miss: true}, layerTestReply{err: layerTestNotFound()}, layerTestLogged(layerTestMsgMissing, b.ref)},
				{"damaged", layerTestReply{miss: true}, damaged, layerTestLogged(layerTestMsgDamaged, b.ref)},
				{"too long", layerTestReply{miss: true}, layerTestReply{body: layerTestLonger(b.body)}, layerTestLoggedTooLong(s, b.ref)},
				{"bad tier", damaged, layerTestReply{body: b.body}, layerTestLogged(layerTestMsgBadTier, b.ref)},
			} {
				t.Run(k.name+"/"+c.name, func(t *testing.T) {
					h := layerTestNew(t, s, layerTestWithTier)
					h.tier.set(b.ref, c.tier)
					h.store.set(b.ref.Key(), c.reply)
					// Other tests check what this Fetch returns.
					h.fetch(what, b.ref)
					h.wantRecords(what, c.record)
				})
			}
		}
	})
}

// L7 and L9: no failure is remembered.
func TestLayerRemembersNoFailure(t *testing.T) {
	const what = "§2, rule 5 of Fetch, §15 property 10"
	refused := errors.New("the store answers 503")
	layerTestEach(t, func(t *testing.T, s seal.Sealer) {
		b := layerTestMake(t, s, seal.KindData, 1, layerTestLimit(seal.KindData))
		for _, c := range []struct {
			name  string
			reply layerTestReply
			want  []error
		}{
			{"missing", layerTestReply{err: layerTestNotFound()}, []error{ErrMissing, store.ErrNotFound}},
			{"the store fails", layerTestReply{err: refused}, []error{refused}},
			{"damaged", layerTestReply{body: layerTestFlip(b.body, 0)}, []error{ErrDamaged, seal.ErrCorrupt}},
			{"too long", layerTestReply{body: layerTestLonger(b.body)}, []error{ErrDamaged}},
		} {
			for _, failures := range []int{1, 2} {
				t.Run(fmt.Sprintf("%s/%d failures", c.name, failures), func(t *testing.T) {
					h := layerTestNew(t, s, nil)
					h.store.set(b.ref.Key(), c.reply)
					for i := range failures {
						data, err := h.fetch(what, b.ref)
						h.wantError(what, b.ref, data, err, c.want...)
						h.wantCalls(what+", each Fetch makes a GET", i, b.ref, layerTestGet)
					}
					h.store.serve(b)
					h.fetchBlock(what+", the block is back", b)
					h.wantCalls(what+", the next Fetch makes a GET", failures, b.ref, layerTestGet)
				})
			}
		}
	})
}

// layerTestLateCtx is a context whose deadline passes when the test says so.
type layerTestLateCtx struct {
	context.Context
	passed chan struct{}
}

func (c *layerTestLateCtx) Done() <-chan struct{} { return c.passed }

func (c *layerTestLateCtx) Err() error {
	select {
	case <-c.passed:
		return context.DeadlineExceeded
	default:
		return nil
	}
}

// L9, the end of the caller's own ctx.
func TestLayerReturnsTheEndOfTheCallersContextBare(t *testing.T) {
	const what = "§2, the caller's own ctx, §15 property 7"
	layerTestEach(t, func(t *testing.T, s seal.Sealer) {
		b := layerTestMake(t, s, seal.KindData, 1, 100)
		for _, want := range []error{context.Canceled, context.DeadlineExceeded} {
			for _, from := range []blockState{blockUnknown, blockKnown} {
				t.Run(fmt.Sprintf("%v/from %v", want, from), func(t *testing.T) {
					h := layerTestNew(t, s, nil)
					if from == blockKnown {
						mustFire(t, h.l.knowledge, b.ref, blockVerified)
					}
					g := h.hold(b)

					ctx, end := context.WithCancel(h.ctx)
					defer end()
					if want == context.DeadlineExceeded {
						late := &layerTestLateCtx{Context: context.Background(), passed: make(chan struct{})}
						ctx, end = late, func() { close(late.passed) }
					}
					call := h.goFetch(ctx, b.ref)
					h.entered(g, what)
					end()
					h.within(call.done, what+": Fetch returns while the GET is held")
					h.wantBare(what, call.data, call.err, want)
					h.idle(what)
					h.wantState(what+", no event", b.ref, from)
					h.wantRecords(what)
					h.wantNotCached(what, b.ref)
				})
			}
		}
	})
}

// L10.
func TestLayerTheOrderOfTheRefusals(t *testing.T) {
	const what = "§2, §9, the order of the refusals"
	layerTestEach(t, func(t *testing.T, s seal.Sealer) {
		b := layerTestMake(t, s, seal.KindData, 1, 100)
		invalid := Ref{Kind: seal.KindData}

		t.Run("closed and invalid", func(t *testing.T) {
			h := layerTestNew(t, s, nil)
			h.within(schedTestDone(h.l.Close), "§12: Close returns")
			for _, ctx := range []context.Context{h.ctx, h.ended()} {
				data, err := h.fetchWith(ctx, what, invalid)
				h.wantError(what, invalid, data, err, ErrClosed)
			}
			h.wantCalls(what, 0, invalid)
		})
		t.Run("invalid and ended", func(t *testing.T) {
			h := layerTestNew(t, s, nil)
			data, err := h.fetchWith(h.ended(), what, invalid)
			h.wantError(what, invalid, data, err, ErrInvalid)
			h.wantCalls(what, 0, invalid)
		})
		t.Run("cached and ended", func(t *testing.T) {
			h := layerTestNew(t, s, nil)
			h.store.serve(b)
			h.fetchBlock(what, b)
			data, err := h.fetchWith(h.ended(), what, b.ref)
			h.wantBlock(what, data, err, b)
			h.wantCalls(what, 0, b.ref, layerTestGet)
		})
		t.Run("not cached and ended", func(t *testing.T) {
			h := layerTestNew(t, s, layerTestWithTier)
			h.store.serve(b)
			// One call could give the right answer by luck.
			for range 50 {
				data, err := h.fetchWith(h.ended(), what, b.ref)
				h.wantBare(what, data, err, context.Canceled)
			}
			h.idle(what)
			h.wantCalls(what+", no request", 0, b.ref)
		})
		t.Run("closed and cached", func(t *testing.T) {
			h := layerTestNew(t, s, nil)
			h.store.serve(b)
			h.fetchBlock(what, b)
			h.within(schedTestDone(h.l.Close), "§12: Close returns")
			data, err := h.fetch(what, b.ref)
			h.wantError(what, b.ref, data, err, ErrClosed)
			h.wantCalls(what, 0, b.ref, layerTestGet)
		})
		t.Run("Prefetch of a cached block", func(t *testing.T) {
			h := layerTestNew(t, s, nil)
			h.store.serve(b)
			h.fetchBlock(what, b)
			h.prefetch(what, h.ctx, b.ref, false)
			h.idle(what)
			h.wantCalls(what, 0, b.ref, layerTestGet)
		})
		t.Run("Prefetch with an ended ctx", func(t *testing.T) {
			h := layerTestNew(t, s, layerTestWithTier)
			h.store.serve(b)
			h.prefetch(what, h.ended(), b.ref, false)
			h.idle(what)
			h.wantCalls(what+", no request", 0, b.ref)
		})
	})
}

// L11, encrypted.
func TestLayerEncryptedRefusesAnotherKind(t *testing.T) {
	const what = "§3, §6, §15 property 8"
	s := layerTestKeyedSealer(t)
	b := layerTestMake(t, s, seal.KindDirent, 1, 100)
	for _, k := range []seal.Kind{seal.KindIndirect, seal.KindInodeFile, seal.KindData} {
		wrong := Ref{Kind: k, Name: b.ref.Name}
		for _, warm := range []bool{false, true} {
			t.Run(fmt.Sprintf("%v/the right kind was read=%v", k, warm), func(t *testing.T) {
				h := layerTestNew(t, s, nil)
				h.store.serve(b)
				// For data, this is the body under b/. For the others, it is the same object.
				h.store.set(wrong.Key(), layerTestReply{body: b.body})
				if warm {
					h.fetchBlock(what, b)
				}
				h.wantDamaged(what, wrong)
			})
		}
	}
}

// L11, plain.
func TestLayerPlainReturnsAnotherKindOfMetadata(t *testing.T) {
	const what = "§3, §15 property 9"
	s := layerTestPlainSealer(t)
	b := layerTestMake(t, s, seal.KindIndirect, 1, 100)
	h := layerTestNew(t, s, nil)
	h.store.serve(b)
	b.ref.Kind = seal.KindDirent
	h.fetchBlock(what, b)
	h.wantCalls(what, 0, b.ref, layerTestGet)
	h.wantState(what, b.ref, blockKnown)
	h.wantRecords(what)
}

// L22.
func TestLayerRefusesABodyWhoseTagPasses(t *testing.T) {
	const what = "§4, §15 property 47, G10 of ADR 0062 §14"
	h := layerTestNew(t, layerTestUnlockKeyed(t, layerTestHex(t, layerTestG2)), nil)
	r := layerTestGoldenRef(t, seal.KindData, "793816da5bfd2537f747497b8c38a150624c0ae0ed7f20b04a2b600af4fc90dd")
	h.store.set(r.Key(), layerTestReply{body: layerTestHex(t, "010c2b8b99e8af24c40cc976fcd23722d4")})
	h.wantDamaged(what, r)
	h.wantRecords(what, layerTestLogged(layerTestMsgDamaged, r))
}

// L23.
func TestLayerAnOpenThatFailsForAnotherReasonIsNoDamage(t *testing.T) {
	const what = "§2, §4, §15 property 50"
	own := errors.New("Go refused to make a cipher")
	layerTestEach(t, func(t *testing.T, s seal.Sealer) {
		failing := &layerTestSealer{Sealer: s, open: func(seal.Kind, seal.Name, []byte) ([]byte, error) { return nil, own }}
		b := layerTestMake(t, s, seal.KindDirent, 1, 100)
		for _, fromTier := range []bool{false, true} {
			for _, from := range []blockState{blockUnknown, blockKnown} {
				t.Run(fmt.Sprintf("tier=%v/from %v", fromTier, from), func(t *testing.T) {
					h := layerTestNew(t, failing, layerTestWithTier)
					if from == blockKnown {
						mustFire(t, h.l.knowledge, b.ref, blockVerified)
					}
					h.store.serve(b)
					want := []string{layerTestTierGet, layerTestGet}
					if fromTier {
						h.tier.set(b.ref, layerTestReply{body: b.body})
						want = want[:1]
					}
					data, err := h.fetch(what, b.ref)
					h.wantError(what, b.ref, data, err, own, ErrFault)
					h.wantCalls(what, 0, b.ref, want...)
					h.wantState(what+", no event", b.ref, from)
					h.wantRecords(what + ", no record")
					h.wantNotCached(what, b.ref)
				})
			}
		}
	})
}

// layerTestEachNewer runs f in both modes, with two sealers. The real one judges a body of
// layerTestNewer itself. The scripted one gives a *seal.BlockVersionError of the test for each
// body of version 4, so the layer is tested also if the real one is wrong.
//
// want is what the error of a Fetch must match if the store has a newer body: ErrNewer, and with
// the scripted sealer its very error too, since the *Error wraps what Open gave (ADR 0063 §2).
func layerTestEachNewer(t *testing.T, f func(t *testing.T, s seal.Sealer, k seal.Kind, want []error)) {
	t.Helper()
	layerTestEach(t, func(t *testing.T, s seal.Sealer) {
		for _, k := range []seal.Kind{seal.KindData, seal.KindDirent} {
			own := &seal.BlockVersionError{Kind: k, Version: 4}
			scripted := &layerTestSealer{Sealer: s, open: func(k seal.Kind, name seal.Name, body []byte) ([]byte, error) {
				if len(body) > 0 && body[0] == 4 {
					return nil, own
				}
				return s.Open(k, name, body)
			}}
			t.Run(fmt.Sprintf("real/%v", k), func(t *testing.T) { f(t, s, k, []error{seal.ErrNewer}) })
			t.Run(fmt.Sprintf("scripted/%v", k), func(t *testing.T) { f(t, scripted, k, []error{own, seal.ErrNewer}) })
		}
	})
}

// wantVersionError checks that the error of a Fetch of r still holds the *seal.BlockVersionError
// for a body of layerTestNewer, so that a caller can name the block version (ADR 0073 §16,
// property 25).
func (h *layerTest) wantVersionError(what string, r Ref, err error) {
	h.t.Helper()
	var newer *seal.BlockVersionError
	if !errors.As(err, &newer) {
		h.t.Errorf("ADR 0063 %s: Fetch of %s returned the error %v, want one that holds a *seal.BlockVersionError", what, r.Key(), err)
		return
	}
	if want := (seal.BlockVersionError{Kind: r.Kind, Version: 4}); *newer != want {
		h.t.Errorf("ADR 0063 %s: the *seal.BlockVersionError for %s is %+v, want %+v", what, r.Key(), *newer, want)
	}
}

// layerTestNewerOptions is a change of the options for the tests of a newer body: a tier, and
// HEAD for every kind.
func layerTestNewerOptions(h *layerTest, o *Options) {
	o.Tier, o.HeadData, o.HeadMeta = h.tier, true, true
}

// Property 10 of ADR 0073 §16, as the layer sees it. The first byte is the block version that the
// filesystem cannot hold, and the plaintext itself follows. In an encrypted filesystem that is the
// regular block that somebody without the key could put there. It is damage in both modes, and the
// next Store repairs it.
func TestLayerABodyOfTheOtherKnownVersionIsDamage(t *testing.T) {
	const what = "§2, §4, §7, §10, ADR 0073 §5 and §16 property 10, the other known version"
	layerTestEach(t, func(t *testing.T, s seal.Sealer) {
		other := byte(1)
		if s.Config().Encrypted {
			other = 0
		}
		for _, k := range allKinds {
			for _, from := range []blockState{blockUnknown, blockKnown} {
				t.Run(fmt.Sprintf("%s/from %v", k.name, from), func(t *testing.T) {
					h := layerTestNew(t, s, nil)
					b := layerTestMake(t, s, k.kind, 1, 100)
					h.startIn(b.ref, from)
					h.store.set(b.ref.Key(), layerTestReply{body: append([]byte{other}, b.plain...)})
					h.wantDamaged(what, b.ref)
					h.wantRecords(what, layerTestLogged(layerTestMsgDamaged, b.ref))

					first := h.calls.count()
					h.uploadBlock(what+", the next Store", b)
					put := h.wantCalls(what+", the next Store", first, b.ref, layerTestPut)[0]
					if !bytes.Equal(put.body, b.body) {
						t.Errorf("ADR 0063 %s: the next Store puts %d bytes that are not the sealed body of %d", what, len(put.body), len(b.body))
					}
					h.wantState(what+", after the next Store", b.ref, blockKnown)
					h.wantRecords(what+", after the next Store",
						layerTestLogged(layerTestMsgDamaged, b.ref), layerTestLogged(layerTestMsgRepaired, b.ref))
					h.another().fetchBlock(what+", after the next Store", b)
				})
			}
		}
	})
}

// L23, the other half, and property 25 of ADR 0073 §16: a body from the store with a block version
// that this release does not know is no fault of strata, and no damage. But the object was not
// verified, so the block becomes Suspect, and the next Store of the content repairs it.
func TestLayerANewerBodyFromTheStore(t *testing.T) {
	const what = "§2, §4, §10, ADR 0073 §16 property 25, from the store"
	layerTestEachNewer(t, func(t *testing.T, s seal.Sealer, k seal.Kind, want []error) {
		b := layerTestMake(t, s, k, 1, 100)
		newer := layerTestNewer(b.body)
		for _, from := range []blockState{blockUnknown, blockKnown} {
			t.Run(fmt.Sprintf("from %v", from), func(t *testing.T) {
				h := layerTestNew(t, s, layerTestNewerOptions)
				h.startIn(b.ref, from)
				h.store.set(b.ref.Key(), layerTestReply{body: newer})

				data, err := h.fetch(what, b.ref)
				h.wantError(what, b.ref, data, err, want...)
				h.wantVersionError(what, b.ref, err)
				h.wantCalls(what+", it is not offered", 0, b.ref, layerTestTierGet, layerTestGet)
				h.wantState(what, b.ref, blockSuspect)
				wantCounts(t, h.l.knowledge, 0, 1, 0)
				h.wantNotCached(what, b.ref)
				h.wantRecords(what + ", no record")
				h.wantStats(what+", it is not counted as damage", b.ref,
					PrefixStats{Gets: 1, GetBytes: int64(len(newer)), CacheMisses: 1, TierMisses: 1})

				// The object has the length of a sound body, so a HEAD would match.
				first := h.calls.count()
				h.uploadBlock(what+", the next Store", b)
				put := h.wantCalls(what+", the next Store asks for no HEAD", first, b.ref, layerTestPut, layerTestTierPut)[0]
				if !bytes.Equal(put.body, b.body) {
					t.Errorf("ADR 0063 %s: the next Store puts %d bytes that are not the sealed body of %d", what, len(put.body), len(b.body))
				}
				h.wantState(what+", after the next Store", b.ref, blockKnown)
				h.wantRecords("§10, an upload that removes a Suspect entry is a repair", layerTestLogged(layerTestMsgRepaired, b.ref))
				h.another().fetchBlock(what+", after the next Store", b)
			})
		}
	})
}

// Property 25 of ADR 0073 §16, the first overflow. A newer body that causes it writes no
// record, and then no later failure is the first overflow (ADR 0063 §7).
func TestLayerANewerBodyThatOverflowsWritesNoRecord(t *testing.T) {
	const what = "§2, §7, ADR 0073 §16 property 25, the first overflow"
	layerTestEachNewer(t, func(t *testing.T, s seal.Sealer, k seal.Kind, want []error) {
		h := layerTestNew(t, s, func(_ *layerTest, o *Options) { o.SuspectEntries = 1 })
		blocks := layerTestMakeAll(t, s, k, 4, 100)
		for _, b := range blocks[:2] {
			h.store.set(b.ref.Key(), layerTestReply{body: layerTestNewer(b.body)})
			data, err := h.fetch(what, b.ref)
			h.wantError(what, b.ref, data, err, want...)
			h.wantVersionError(what, b.ref, err)
			h.wantState(what, b.ref, blockSuspect)
		}
		wantCounts(t, h.l.knowledge, 0, 1, 1)
		h.wantRecords(what + ", no record")

		damaged := blocks[2]
		h.store.set(damaged.ref.Key(), layerTestReply{body: layerTestFlip(damaged.body, 0)})
		h.wantDamaged(what+", damage after it", damaged.ref)
		wantCounts(t, h.l.knowledge, 0, 1, 2)
		h.wantRecords(what+", damage after it", layerTestLogged(layerTestMsgDamaged, damaged.ref))
		h.wantState(what+", a block never seen", blocks[3].ref, blockSuspect)
	})
}

// Property 25 of ADR 0073 §16, from the tier: the entry goes, and the store decides.
func TestLayerANewerBodyFromTheTier(t *testing.T) {
	const what = "§4, §10, ADR 0073 §16 property 25, from the tier"
	layerTestEachNewer(t, func(t *testing.T, s seal.Sealer, k seal.Kind, want []error) {
		b := layerTestMake(t, s, k, 1, 100)
		n := int64(len(b.body))
		badTier := layerTestRecord{slog.LevelWarn, layerTestMsgBadTier, b.ref, seal.ErrNewer.Error()}
		for _, c := range []struct {
			name    string
			stored  []byte
			want    []error // nil for a block that is good in the store
			state   blockState
			stats   PrefixStats
			records []layerTestRecord
		}{
			{
				"the store has a good body", b.body, nil, blockKnown,
				PrefixStats{Gets: 1, GetBytes: n, CacheMisses: 1, TierDamaged: 1},
				[]layerTestRecord{badTier},
			},
			{
				"the store has a damaged body", layerTestFlip(b.body, len(b.body)-1), []error{ErrDamaged, seal.ErrCorrupt}, blockSuspect,
				PrefixStats{Gets: 1, GetBytes: n, CacheMisses: 1, TierDamaged: 1, Damaged: 1},
				[]layerTestRecord{badTier, layerTestLogged(layerTestMsgDamaged, b.ref)},
			},
			{
				"the store has a newer body too", layerTestNewer(b.body), want, blockSuspect,
				PrefixStats{Gets: 1, GetBytes: n, CacheMisses: 1, TierDamaged: 1},
				[]layerTestRecord{badTier},
			},
		} {
			t.Run(c.name, func(t *testing.T) {
				h := layerTestNew(t, s, layerTestNewerOptions)
				h.tier.set(b.ref, layerTestReply{body: layerTestNewer(b.body)})
				h.store.set(b.ref.Key(), layerTestReply{body: c.stored})

				data, err := h.fetch(what, b.ref)
				if c.want == nil {
					h.wantBlock(what, data, err, b)
					h.wantCalls(what, 0, b.ref, layerTestTierGet, layerTestDrop, layerTestGet, layerTestTierPut)
					h.wantCached(what, b)
				} else {
					h.wantError(what, b.ref, data, err, c.want...)
					if c.stored[0] == 4 {
						h.wantVersionError(what, b.ref, err)
					}
					h.wantCalls(what, 0, b.ref, layerTestTierGet, layerTestDrop, layerTestGet)
					h.wantNotCached(what, b.ref)
				}
				h.wantState(what, b.ref, c.state)
				h.wantRecords(what, c.records...)
				h.wantStats(what, b.ref, c.stats)
			})
		}
	})
}
