package volume_test

// Tests 21 and 37 of ADR 0067 §13: what Open reads and refuses (§7), the level that is
// judged first (§1), and the contract of Open, Info, Sealer and RefreshEvery (§12).

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"testing"
	"time"

	"strata/internal/fsinfo"
	"strata/internal/inode"
	"strata/internal/policy"
	"strata/internal/seal"
	"strata/internal/store"
	"strata/internal/volume"
)

const configDamagedText = ": strata-config is damaged; restore it from your copy"

const nothingText = ` holds no filesystem; make one with "strata admin create"`

const aloneText = ` holds strata-config and nothing else; if its creation was interrupted, "strata admin create --resume" finishes it; if not, strata-config was copied from another filesystem`

// TestOpen covers test 37 of ADR 0067 §13 for a success, and what the Volume then says.
func TestOpen(t *testing.T) {
	each(t, allModes, func(t *testing.T, encrypted bool, m mode) {
		f := newFilesystem(t, encrypted)
		first := f.info(4)
		payload := f.put(f.next(first, 7))
		v := f.mustOpen(m)
		f.wantRequests("Open", reqConfig, reqRoot, reqFsinfo)
		f.wantLog("Open at level 1")
		f.wantInfo("after Open", v.Info(), f.decoded(payload))
		if got, want := v.Sealer().Config(), f.sealer.Config(); got != want {
			t.Errorf("the Sealer has the Config %+v, want %+v (ADR 0067 §12)", got, want)
		}
		if got := v.RefreshEvery(); got != 60*time.Second {
			t.Errorf("RefreshEvery = %v, want 60s for both kinds of mount (ADR 0067 §9, §12)", got)
		}
	})
}

// TestRefreshEveryDoesNotDependOnW covers ADR 0067 §9: the interval is 60 s for every
// filesystem, since W is at least 3,600 s.
func TestRefreshEveryDoesNotDependOnW(t *testing.T) {
	for _, m := range allModes {
		for _, window := range []uint32{3600, 1<<32 - 1} {
			f := newFilesystem(t, false)
			i := f.info(5)
			i.Window = window
			f.put(i)
			if got := f.mustOpen(m).RefreshEvery(); got != 60*time.Second {
				t.Errorf("%s: RefreshEvery with a window of %d s = %v, want 60s (ADR 0067 §9)", m.name, window, got)
			}
		}
	}
}

// TestSealerOutlivesTheKey covers ADR 0067 §12: the Sealer works after the key was
// destroyed. f.open has destroyed it.
func TestSealerOutlivesTheKey(t *testing.T) {
	each(t, allModes, func(t *testing.T, encrypted bool, m mode) {
		f := newFilesystem(t, encrypted)
		f.put(f.info(5))
		s := f.mustOpen(m).Sealer()
		plaintext := []byte("strata")
		want, err := f.sealer.Name(seal.KindInodeFile, plaintext)
		if err != nil {
			t.Fatalf("Name by the sealer of this test: %v", err)
		}
		if got, err := s.Name(seal.KindInodeFile, plaintext); err != nil || got != want {
			t.Errorf("Name after Destroy = %x, %v, want %x (ADR 0067 §12)", got, err, want)
		}
		object, err := s.SealFsinfo(plaintext)
		if err != nil {
			t.Fatalf("SealFsinfo after Destroy: %v, want an object (ADR 0067 §12)", err)
		}
		if got, err := f.sealer.OpenFsinfo(object); err != nil || !bytes.Equal(got, plaintext) {
			t.Errorf("an fsinfo that was sealed after Destroy opens as %x, %v, want %x (ADR 0067 §12)", got, err, plaintext)
		}
	})
}

// TestOpenFindsOutWhatIsThere covers tests 21 and 37 of ADR 0067 §13: each cell of
// "Finding out what is there", with its text and its requests. It also covers each row of
// the table of volume.ErrLost in ADR 0070 §3.
func TestOpenFindsOutWhatIsThere(t *testing.T) {
	const (
		nothing   = nothingText
		formatTwo = ` holds a strata filesystem of bucket format 2, and this release reads format 3; make a new filesystem in another, empty bucket with "strata admin create", and copy the files into it as the README says`
		noConfig  = ` holds strata data but no strata-config; restore strata-config from your copy`
		alone     = aloneText
		blocks    = ` holds strata-config and blocks but no fsinfo; if its creation was interrupted, "strata admin create --resume" finishes it; if not, fsinfo was lost`
	)
	foreign := func(quoted string) string {
		return ` holds no strata filesystem, but it holds ` + quoted + `, which strata did not write`
	}
	beside := func(quoted string) string {
		return ` holds strata-config but no fsinfo, and it holds ` + quoted + `, which strata did not write`
	}
	noConfigAt := []string{reqConfig, reqRoot, reqHeadFsinfo, reqListData, reqListMeta, reqListAll}
	noFsinfoAt := []string{reqConfig, reqRoot, reqFsinfo, reqListData, reqListMeta, reqListAll}
	long, bytesFF := strings.Repeat("k", 1024), strings.Repeat("\xff", 1024)
	odd := "x\"\n\xff\u00e9"

	// Of a longer key, the first 1,024 bytes are quoted (§7). Those of split end in the middle
	// of a character, so the text has its first byte and not the character.
	longer, longerQuoted := long+"k", `"`+long+`"...`
	split, splitQuoted := long[:1023]+"\u00e9 and more", `"`+long[:1023]+`\xc3"...`

	// digits is the name of a block in its key (ADR 0070 §3). The three after it are almost
	// one.
	digits := strings.Repeat("0a", 32)
	short, tooLong, upper := digits[:63], digits+"0", digits[:63]+"A"
	none, lost := asNone(), is(volume.ErrLost)

	for _, tc := range []struct {
		what     string
		config   bool
		keys     []string
		text     string
		want     check
		requests []string
	}{
		{"nothing", false, nil, nothing, none, noConfigAt},
		{"root", false, []string{"root"}, formatTwo, none, noConfigAt[:2]},
		{"root and all else", false, []string{"a", "b/1", "fsinfo", "m/1", "root"}, formatTwo, none, noConfigAt[:2]},
		{"fsinfo", false, []string{"fsinfo"}, noConfig, lost, noConfigAt[:3]},
		{"fsinfo, blocks and a foreign object", false, []string{"a", "b/1", "fsinfo", "m/1"}, noConfig, lost, noConfigAt[:3]},
		{"a data block", false, []string{"b/1"}, noConfig, none, noConfigAt[:4]},
		{"many blocks and a foreign object", false, []string{"a", "b/1", "b/2", "m/1", "m/2"}, noConfig, none, noConfigAt[:4]},
		{"a block of metadata", false, []string{"m/1"}, noConfig, none, noConfigAt[:5]},
		{"a block of metadata and a foreign object", false, []string{"a", "m/1"}, noConfig, none, noConfigAt[:5]},
		{"one foreign object", false, []string{"photo.jpg"}, foreign(`"photo.jpg"`), none, noConfigAt},
		{"three foreign objects", false, []string{"z", "c", "k"}, foreign(`"c"`), none, noConfigAt},
		{"keys that are almost those of strata", false, []string{"fsinfo.bak", "root/1"}, foreign(`"fsinfo.bak"`), none, noConfigAt},
		{"a key without the slash of a block", false, []string{"b"}, foreign(`"b"`), none, noConfigAt},
		{"an odd foreign key", false, []string{odd}, foreign(`"x\"\n\xff\u00e9"`), none, noConfigAt},
		{"a foreign key of 1,024 bytes", false, []string{long}, foreign(`"` + long + `"`), none, noConfigAt},
		{"a foreign key of 1,024 bytes 0xff", false, []string{bytesFF}, foreign(`"` + strings.Repeat(`\xff`, 1024) + `"`), none, noConfigAt},
		{"a foreign key of 1,025 bytes", false, []string{longer}, foreign(longerQuoted), none, noConfigAt},
		{"a foreign key with a character across byte 1,024", false, []string{split}, foreign(splitQuoted), none, noConfigAt},

		{"the key of a chunk", false, []string{"b/" + digits}, noConfig, lost, noConfigAt[:4]},
		{"the key of a block of metadata", false, []string{"m/" + digits}, noConfig, lost, noConfigAt[:5]},
		{"b/ and 63 digits", false, []string{"b/" + short}, noConfig, none, noConfigAt[:4]},
		{"b/ and 65 digits", false, []string{"b/" + tooLong}, noConfig, none, noConfigAt[:4]},
		{"b/ and an upper-case digit", false, []string{"b/" + upper}, noConfig, none, noConfigAt[:4]},
		{"b/photo.jpg", false, []string{"b/photo.jpg"}, noConfig, none, noConfigAt[:4]},
		{"m/ and 63 digits", false, []string{"m/" + short}, noConfig, none, noConfigAt[:5]},
		{"m/ and 65 digits", false, []string{"m/" + tooLong}, noConfig, none, noConfigAt[:5]},
		{"m/ and an upper-case digit", false, []string{"m/" + upper}, noConfig, none, noConfigAt[:5]},
		{"the key of a chunk, after another key", false, []string{"b/!", "b/" + digits}, noConfig, none, noConfigAt[:4]},

		{"strata-config alone", true, nil, alone, none, noFsinfoAt},
		{"strata-config and root", true, []string{"root"}, formatTwo, none, noFsinfoAt[:2]},
		{"strata-config, root and all else", true, []string{"a", "b/1", "fsinfo", "m/1", "root"}, formatTwo, none, noFsinfoAt[:2]},
		{"strata-config and a data block", true, []string{"b/1"}, blocks, none, noFsinfoAt[:4]},
		{"strata-config, blocks and a foreign object", true, []string{"a", "b/1", "m/1"}, blocks, none, noFsinfoAt[:4]},
		{"strata-config and a block of metadata", true, []string{"m/1"}, blocks, none, noFsinfoAt[:5]},
		{"strata-config and a foreign object before it", true, []string{"a"}, beside(`"a"`), none, noFsinfoAt},
		{"strata-config and a foreign object after it", true, []string{"z"}, beside(`"z"`), none, noFsinfoAt},
		{"strata-config and two foreign objects", true, []string{"z", "a"}, beside(`"a"`), none, noFsinfoAt},
		{"strata-config and an odd foreign key", true, []string{odd}, beside(`"x\"\n\xff\u00e9"`), none, noFsinfoAt},
		{"strata-config and a foreign key of 1,024 bytes", true, []string{long}, beside(`"` + long + `"`), none, noFsinfoAt},
		{"strata-config and a foreign key of 1,025 bytes", true, []string{longer}, beside(longerQuoted), none, noFsinfoAt},
		{"strata-config and a foreign key with a character across byte 1,024", true, []string{split}, beside(splitQuoted), none, noFsinfoAt},

		{"strata-config and the key of a chunk", true, []string{"b/" + digits}, blocks, lost, noFsinfoAt[:4]},
		{"strata-config and the key of a block of metadata", true, []string{"m/" + digits}, blocks, none, noFsinfoAt[:5]},
		{"strata-config, b/ and 63 digits", true, []string{"b/" + short}, blocks, none, noFsinfoAt[:4]},
		{"strata-config, b/ and 65 digits", true, []string{"b/" + tooLong}, blocks, none, noFsinfoAt[:4]},
		{"strata-config, b/ and an upper-case digit", true, []string{"b/" + upper}, blocks, none, noFsinfoAt[:4]},
		{"strata-config and b/photo.jpg", true, []string{"b/photo.jpg"}, blocks, none, noFsinfoAt[:4]},
		{"strata-config and the key of a chunk, after another key", true, []string{"b/!", "b/" + digits}, blocks, none, noFsinfoAt[:4]},
	} {
		t.Run(tc.what, func(t *testing.T) {
			each(t, allModes, func(t *testing.T, encrypted bool, m mode) {
				f := newFilesystem(t, encrypted)
				if !tc.config {
					f.store.remove(configKey)
				}
				for _, key := range tc.keys {
					f.store.set(key, []byte("x"))
				}
				f.wantRefused(f.ctx, tc.what, m, theName+tc.text, tc.want, tc.requests...)
			})
		})
	}
}

// TestOpenJudgesTheConfiguration covers test 21 of ADR 0067 §13 for a strata-config that
// is damaged, too long or of another format. All else in the bucket would be refused
// too, so the order shows.
func TestOpenJudgesTheConfiguration(t *testing.T) {
	formatFourObject := []byte("strata filesystem configuration\nformat 4\n")
	for _, tc := range []struct {
		what   string
		change func(object []byte) []byte
		text   string
		want   check
	}{
		{"without its last byte", func(o []byte) []byte { return o[:len(o)-1] }, configDamagedText, is(seal.ErrConfigDamaged)},
		{"empty", func([]byte) []byte { return []byte{} }, configDamagedText, is(seal.ErrConfigDamaged)},
		{"1,024 bytes 'x'", func([]byte) []byte { return bytes.Repeat([]byte("x"), 1024) }, configDamagedText, is(seal.ErrConfigDamaged)},
		{"1,025 bytes that begin well", func(o []byte) []byte { return append(o, make([]byte, 1025-len(o))...) },
			configDamagedText, is(seal.ErrConfigDamaged)},
		{"1,025 bytes that say format 4", func([]byte) []byte {
			return append(bytes.Clone(formatFourObject), make([]byte, 1025-len(formatFourObject))...)
		}, configDamagedText, is(seal.ErrConfigDamaged)},
		{"of format 4", func([]byte) []byte { return formatFourObject }, ": strata-config: " + formatFour, asFormat(4)},
	} {
		t.Run(tc.what, func(t *testing.T) {
			each(t, allModes, func(t *testing.T, encrypted bool, m mode) {
				f := newFilesystem(t, encrypted)
				object, _, _ := f.store.object(configKey)
				f.store.set(configKey, tc.change(object))
				f.store.set(rootKey, []byte("x"))
				f.wantRefused(f.ctx, "a strata-config "+tc.what, m, theName+tc.text, tc.want, reqConfig)
			})
		})
	}
}

// TestOpenJudgesTheKey covers test 21 of ADR 0067 §13 for the key. The bucket holds a
// root too, which is not looked for.
func TestOpenJudgesTheKey(t *testing.T) {
	for _, m := range allModes {
		for _, tc := range []struct {
			what      string
			encrypted bool // the filesystem
			change    func(t *testing.T, f *filesystem, o *volume.Options)
			err       error
		}{
			{"no key for an encrypted filesystem", true, func(_ *testing.T, _ *filesystem, o *volume.Options) {
				o.Encrypted, o.Key = false, nil
			}, policy.ErrKeyMissing},
			{"a key for a plain filesystem", false, func(t *testing.T, _ *filesystem, o *volume.Options) {
				o.Encrypted, o.Key = true, newKey(t, randomKey(t))
			}, policy.ErrKeyNotUsed},
			{"another key", true, func(t *testing.T, _ *filesystem, o *volume.Options) {
				o.Key = newKey(t, randomKey(t))
			}, policy.ErrKeyMismatch},
			{"a destroyed key", true, func(t *testing.T, _ *filesystem, o *volume.Options) {
				if err := o.Key.Destroy(); err != nil {
					t.Fatalf("Destroy of a live key: %v, want nil (ADR 0062 §10)", err)
				}
			}, seal.ErrKeySpent},
		} {
			t.Run(m.name+", "+tc.what, func(t *testing.T) {
				f := newFilesystem(t, tc.encrypted)
				f.store.set(rootKey, []byte("x"))
				o := f.options(m)
				tc.change(t, f, &o)
				text := theName + ": " + tc.err.Error()
				if errors.Is(tc.err, seal.ErrKeySpent) {
					object, _, _ := f.store.object(configKey)
					_, err := seal.UnlockKeyed(object, o.Key)
					if err == nil {
						t.Fatal("UnlockKeyed with a destroyed key gives no error (ADR 0062 §10)")
					}
					text = theName + ": " + err.Error()
				}
				v, err := volume.Open(f.ctx, o)
				if v != nil {
					t.Errorf("Open gives a Volume beside the error %v, want nil (ADR 0067 §7)", err)
				}
				f.wantError("Open", err, text, is(tc.err))
				f.wantRequests("Open", reqConfig)
				f.wantLog("an Open that fails")
			})
		}
	}
}

// TestOpenJudgesFsinfo covers test 21 of ADR 0067 §13 for an fsinfo that cannot be used,
// with one read of it. A writable mount refuses level 2 before it looks at the rest.
func TestOpenJudgesFsinfo(t *testing.T) {
	requests := []string{reqConfig, reqRoot, reqFsinfo}
	each(t, allModes, func(t *testing.T, encrypted bool, m mode) {
		for _, x := range faults() {
			f := newFilesystem(t, encrypted)
			x.set(f, f.info(5), 2)
			f.wantRefused(f.ctx, x.what, m, f.wantText(x), x.want, requests...)
		}
		for _, x := range higherFaults() {
			f := newFilesystem(t, encrypted)
			x.set(f, f.info(5), 2)
			text, want := f.wantText(x), x.want
			if !m.readOnly {
				text, want = theName+": "+levelTwoRefusal, asLevel(2)
			}
			f.wantRefused(f.ctx, x.what, m, text, want, requests...)
		}
	})
}

// TestOpenOfAHigherLevel covers test 21 of ADR 0067 §13 for a sound fsinfo of level 2: a
// writable mount is refused, and a read-only one succeeds and logs the warning once.
func TestOpenOfAHigherLevel(t *testing.T) {
	each(t, allModes, func(t *testing.T, encrypted bool, m mode) {
		for _, tc := range []struct {
			what   string
			change func(payload []byte) []byte
		}{
			{"nothing else is new", func(p []byte) []byte { return p }},
			{"added bytes", func(p []byte) []byte { return append(p, 0xaa, 0xbb, 0xcc) }},
			{"the reserved byte", func(p []byte) []byte {
				p[offReserved] = 0xff
				return p
			}},
			{"a newer retained root", func(p []byte) []byte { return newerRecord(p, offRoots+rootRecord) }},
		} {
			f := newFilesystem(t, encrypted)
			payload := tc.change(atLevel(f.encode(f.next(f.info(4), 5)), 2))
			f.putPayload(payload)
			what := "level 2, " + tc.what
			if !m.readOnly {
				f.wantRefused(f.ctx, what, m, theName+": "+levelTwoRefusal, asLevel(2), reqConfig, reqRoot, reqFsinfo)
				continue
			}
			v := f.mustOpen(m)
			f.wantRequests(what, reqConfig, reqRoot, reqFsinfo)
			f.wantInfo(what, v.Info(), f.decoded(payload))
			f.wantLog(what, line(slog.LevelWarn, theName+": "+levelTwoWarning))
		}
	})
}

// TestOpenWithDeflate covers property 31 of ADR 0073 §19: the level decides what Open does
// with a strata-config that says compression deflate, and never the word.
func TestOpenWithDeflate(t *testing.T) {
	requests := []string{reqConfig, reqRoot, reqFsinfo}
	each(t, allModes, func(t *testing.T, encrypted bool, m mode) {
		f := newFilesystem(t, encrypted)
		f.useChunkAndCompression(maxChunk, seal.CompressionDeflate)
		payload := f.put(f.info(5))
		v := f.mustOpen(m)
		f.wantRequests("Open with deflate at level 1", requests...)
		f.wantLog("Open with deflate at level 1")
		f.wantInfo("with deflate at level 1", v.Info(), f.decoded(payload))
		if got, want := v.Sealer().Config(), f.sealer.Config(); got != want {
			t.Errorf("the Sealer has the Config %+v, want %+v, with compression deflate (ADR 0073 §19)", got, want)
		}
		if !m.readOnly {
			if err := v.Swap(f.ctx, v.Info().Active, v.Info().Change+1); err != nil {
				t.Errorf("Swap with deflate at level 1 = %v, want nil (ADR 0073 §19)", err)
			}
			for _, r := range f.log.take() {
				text := strings.ToLower(fmt.Sprintf("%s %v", r.message, r.fields))
				if strings.Contains(text, "compress") || strings.Contains(text, "deflate") {
					t.Errorf("the record %q speaks of compression, want no such record (ADR 0073 §19)", text)
				}
			}
		}

		f = newFilesystem(t, encrypted)
		f.useChunkAndCompression(maxChunk, seal.CompressionDeflate)
		payload = atLevel(f.encode(f.info(5)), 2)
		f.putPayload(payload)
		const what = "deflate at level 2"
		if !m.readOnly {
			f.wantRefused(f.ctx, what, m, theName+": "+levelTwoRefusal, asLevel(2), requests...)
			return
		}
		v = f.mustOpen(m)
		f.wantRequests(what, requests...)
		f.wantInfo(what, v.Info(), f.decoded(payload))
		f.wantLog(what, line(slog.LevelWarn, theName+": "+levelTwoWarning))
	})
}

// TestOpenLogsSnapshots covers ADR 0067 §5, §7 and §9: a reference that is not zero is
// logged once, beside the warning of the level if that is due.
func TestOpenLogsSnapshots(t *testing.T) {
	each(t, allModes, func(t *testing.T, encrypted bool, m mode) {
		for _, at := range []int{0, 255} {
			f := newFilesystem(t, encrypted)
			i := f.info(5)
			i.Snapshots[at] = 1
			payload := f.put(i)
			v := f.mustOpen(m)
			f.wantInfo("with snapshots", v.Info(), f.decoded(payload))
			f.wantLog(fmt.Sprintf("byte %d of the reference is 1", at), line(slog.LevelInfo, theName+": "+snapshotsText))
			if !m.readOnly {
				continue
			}
			f.putPayload(atLevel(payload, 2))
			f.mustOpen(m)
			f.wantLog("level 2 with snapshots", line(slog.LevelInfo, theName+": "+snapshotsText),
				line(slog.LevelWarn, theName+": "+levelTwoWarning))
		}
	})
}

// TestOpenNamesTheStore covers ADR 0067 §7: only a store.ReadOnly loses the end of its
// name. The name of a store that ends so by itself stays.
func TestOpenNamesTheStore(t *testing.T) {
	const name = "/srv/copy (read-only)"
	for _, m := range allModes {
		f := newFilesystem(t, false)
		f.store.setName(name)
		f.wantRefused(f.ctx, "strata-config alone", m, name+
			` holds strata-config and nothing else; if its creation was interrupted, "strata admin create --resume" finishes it; if not, strata-config was copied from another filesystem`,
			asNone(), reqConfig, reqRoot, reqFsinfo, reqListData, reqListMeta, reqListAll)
	}
}

// TestOpenArguments covers ADR 0067 §12 and test 21 of §13: a wrong argument gives its
// error as it is, without a request. Objects and Log are judged before the key.
func TestOpenArguments(t *testing.T) {
	each(t, allModes, func(t *testing.T, encrypted bool, m mode) {
		for _, tc := range []struct {
			what   string
			change func(t *testing.T, o *volume.Options)
			want   error
		}{
			{"nil Objects", func(_ *testing.T, o *volume.Options) { o.Objects = nil }, volume.ErrInvalid},
			{"a nil Log", func(_ *testing.T, o *volume.Options) { o.Log = nil }, volume.ErrInvalid},
			{"Encrypted and a nil key", func(_ *testing.T, o *volume.Options) { o.Encrypted, o.Key = true, nil }, seal.ErrNoKey},
			{"a key without Encrypted", func(t *testing.T, o *volume.Options) {
				o.Encrypted, o.Key = false, newKey(t, randomKey(t))
			}, volume.ErrInvalid},
			{"nil Objects, Encrypted and a nil key", func(_ *testing.T, o *volume.Options) {
				o.Objects, o.Encrypted, o.Key = nil, true, nil
			}, volume.ErrInvalid},
			{"a nil Log, Encrypted and a nil key", func(_ *testing.T, o *volume.Options) {
				o.Log, o.Encrypted, o.Key = nil, true, nil
			}, volume.ErrInvalid},
		} {
			f := newFilesystem(t, encrypted)
			f.put(f.info(5))
			o := f.options(m)
			tc.change(t, &o)
			v, err := volume.Open(f.ctx, o)
			if v != nil || err != tc.want {
				t.Errorf("%s: Open gives a Volume: %v, and the error %v, want none and %q itself (ADR 0067 §12)", tc.what, v != nil, err, tc.want)
			}
			f.wantRequests(tc.what)
			f.wantLog(tc.what)
		}
	})
}

// chain is a bucket with the requests that an Open of it makes.
type chain struct {
	what     string
	set      func(f *filesystem)
	requests []string
}

func chains() []chain {
	return []chain{
		{"a sound filesystem", func(f *filesystem) { f.put(f.info(5)) }, []string{reqConfig, reqRoot, reqFsinfo}},
		{"an empty bucket", func(f *filesystem) { f.store.remove(configKey) },
			[]string{reqConfig, reqRoot, reqHeadFsinfo, reqListData, reqListMeta, reqListAll}},
		{"strata-config alone", func(*filesystem) {},
			[]string{reqConfig, reqRoot, reqFsinfo, reqListData, reqListMeta, reqListAll}},
	}
}

// objectOf is K of ADR 0067 §7 for a request, or "" for a listing.
func objectOf(request string) string {
	switch request {
	case reqConfig:
		return configKey
	case reqRoot:
		return rootKey
	case reqFsinfo, reqHeadFsinfo:
		return fsinfoKey
	}
	return ""
}

// unreadable is the text of ADR 0067 §7 for a request that gave err.
func unreadable(request string, err error) string {
	if key := objectOf(request); key != "" {
		return theName + ": " + key + " cannot be read: " + err.Error()
	}
	return theName + ": the objects cannot be listed: " + err.Error()
}

const listNotFoundText = `: the store answers "not found" to a listing; make sure that the bucket exists, and that its name and --endpoint are right`

// TestOpenStopsAtARequestThatFails covers test 37 of ADR 0067 §13: each request in turn
// fails, or finds a context that has ended. No request follows it.
func TestOpenStopsAtARequestThatFails(t *testing.T) {
	for _, c := range chains() {
		t.Run(c.what, func(t *testing.T) {
			each(t, allModes, func(t *testing.T, encrypted bool, m mode) {
				for n, req := range c.requests {
					until := c.requests[:n+1]

					f := newFilesystem(t, encrypted)
					c.set(f)
					f.store.scriptRead(n, readScript{err: errFailed})
					f.wantRefused(f.ctx, req+" fails", m, unreadable(req, errFailed), is(errFailed), until...)

					f = newFilesystem(t, encrypted)
					c.set(f)
					ctx, cancel := context.WithCancel(f.ctx)
					f.store.hooks(func(at int, _ request) {
						if at == n {
							cancel()
						}
					}, nil)
					f.wantRefused(ctx, req+" finds an ended context", m, unreadable(req, context.Canceled), is(context.Canceled), until...)
					cancel()

					if objectOf(req) != "" {
						continue
					}
					f = newFilesystem(t, encrypted)
					c.set(f)
					f.store.scriptRead(n, readScript{err: err404})
					f.wantRefused(f.ctx, req+" gives not found", m, theName+listNotFoundText, is(store.ErrNotFound), until...)
				}
			})
		})
	}
}

// TestOpenWhenAnObjectAppears covers "the first foreign object is named" of ADR 0067 §7.
// Another process stores an object of strata just before the last listing, when the
// requests for it are done. The refusal does not say that strata did not write it.
func TestOpenWhenAnObjectAppears(t *testing.T) {
	keys := []string{"b/1", "m/1", fsinfoKey, rootKey}
	for _, tc := range []struct {
		what     string
		config   bool
		keys     []string
		text     string
		requests []string
	}{
		{"an empty bucket", false, append([]string{configKey}, keys...), nothingText,
			[]string{reqConfig, reqRoot, reqHeadFsinfo, reqListData, reqListMeta, reqListAll}},
		{"strata-config alone", true, keys, aloneText,
			[]string{reqConfig, reqRoot, reqFsinfo, reqListData, reqListMeta, reqListAll}},
	} {
		each(t, allModes, func(t *testing.T, encrypted bool, m mode) {
			for _, key := range tc.keys {
				f := newFilesystem(t, encrypted)
				if !tc.config {
					f.store.remove(configKey)
				}
				f.store.hooks(func(n int, _ request) {
					if n == len(tc.requests)-1 {
						f.store.set(key, []byte("x"))
					}
				}, nil)
				f.wantRefused(f.ctx, tc.what+", and "+key+" appears", m, theName+tc.text, asNone(), tc.requests...)
			}
		})
	}
}

// TestOpenWithAnEndedContext covers ADR 0067 §7: Open sends the first request all the
// same, and the error is that of the context.
func TestOpenWithAnEndedContext(t *testing.T) {
	for _, m := range allModes {
		f := newFilesystem(t, false)
		f.put(f.info(5))
		ctx, cancel := context.WithCancel(f.ctx)
		cancel()
		f.wantRefused(ctx, "an ended context", m, unreadable(reqConfig, context.Canceled), is(context.Canceled), reqConfig)
	}
}

// TestOpenOfABucketThatDoesNotExist covers test 37 of ADR 0067 §13: every request gives
// store.ErrNotFound, and the text does not advise to create a filesystem.
func TestOpenOfABucketThatDoesNotExist(t *testing.T) {
	each(t, allModes, func(t *testing.T, encrypted bool, m mode) {
		f := newFilesystem(t, encrypted)
		f.store.vanish()
		f.wantRefused(f.ctx, "no bucket", m, theName+listNotFoundText, is(store.ErrNotFound),
			reqConfig, reqRoot, reqHeadFsinfo, reqListData)
		_, err := f.open(f.ctx, m)
		for _, advice := range []string{"strata create", "strata admin create"} {
			if err != nil && strings.Contains(err.Error(), advice) {
				t.Errorf("Open of a bucket that does not exist says %q, want no advice to create a filesystem (ADR 0067 §7)", err)
			}
		}
	})
}

// TestOpenDoesNotLookAtRecordOne covers ADR 0067 §7 and §12: Open does steps 2 to 8, and
// step 9 is the caller's. The active root here names a block that nobody stored.
func TestOpenDoesNotLookAtRecordOne(t *testing.T) {
	for _, m := range allModes {
		f := newFilesystem(t, false)
		i := f.info(5)
		i.Active = activeRoot(0xee)
		f.put(i)
		if got := f.mustOpen(m).Info().Active; got != i.Active {
			t.Errorf("%s: Info().Active = %+v, want %+v (ADR 0067 §12)", m.name, got, i.Active)
		}
		f.wantRequests(m.name, reqConfig, reqRoot, reqFsinfo)
	}
}

// TestLevelErrorIsNotDamage covers ADR 0067 §1: a release never calls a filesystem
// damaged that it only does not know.
func TestLevelErrorIsNotDamage(t *testing.T) {
	f := newFilesystem(t, false)
	f.putPayload(atLevel(noWindow(f.encode(f.info(5))), 2))
	_, err := f.open(f.ctx, writable)
	for _, damage := range []error{fsinfo.ErrDamaged, inode.ErrDamaged, seal.ErrCorrupt} {
		if errors.Is(err, damage) {
			t.Errorf("a writable Open at level 2 gives %v, which matches %q, want no error for damage (ADR 0067 §1)", err, damage)
		}
	}
	f.wantError("a writable Open at level 2", err, theName+": "+levelTwoRefusal, asLevel(2))
}
