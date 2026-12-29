package volume_test

// Tests 16 and 18 of ADR 0067 §13 for JudgeCreation: each row of the tables of §6, with its
// text, what the error matches, and every request. The cases of Run are not here.

import (
	"bytes"
	"context"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"strata/internal/inode"
	"strata/internal/policy"
	"strata/internal/seal"
	"strata/internal/store"
	"strata/internal/volume"
)

// TestJudgeNothing covers test 16 of ADR 0067 §13 for the row "nothing" of §6.
func TestJudgeNothing(t *testing.T) {
	eachCreation(t, func(t *testing.T, encrypted, resume bool) {
		c := newEmptyBucket(t, encrypted).try("an empty bucket", resume)
		if resume {
			c.refused(noResumeText, asNone(), after4()...)
			return
		}
		c.accepted(after4()...)
	})
}

// TestJudgeFormatTwo covers test 16 of ADR 0067 §13 for the row "root" of §6. It comes
// before all else.
func TestJudgeFormatTwo(t *testing.T) {
	eachCreation(t, func(t *testing.T, encrypted, resume bool) {
		f := newEmptyBucket(t, encrypted)
		f.setAll(rootKey)
		f.try("root alone", resume).refused(formatTwoAll, asNone(), reqConfig, reqRoot)
		f.setAll("a", "b/1", fsinfoKey, "m/1")
		f.try("root and all else", resume).refused(formatTwoAll, asNone(), reqConfig, reqRoot)
		f.store.set(configKey, f.config())
		f.try("root, a sound strata-config and all else", resume).refused(formatTwoAll, asNone(), reqConfig, reqRoot)
		f.setAll(configKey)
		f.try("root, a damaged strata-config and all else", resume).refused(formatTwoAll, asNone(), reqConfig, reqRoot)
	})
}

// TestJudgeFsinfo covers test 16 of ADR 0067 §13 for the row "fsinfo, and strata-config in
// any state" of §6: texts 6 and 7.
func TestJudgeFsinfo(t *testing.T) {
	eachCreation(t, func(t *testing.T, encrypted, resume bool) {
		for _, tc := range []struct {
			what   string
			config func(f *filesystem) []byte
		}{
			{"a sound strata-config", (*filesystem).config},
			{"a damaged strata-config", func(f *filesystem) []byte { return f.config()[1:] }},
			{"a strata-config of another key", func(f *filesystem) []byte { return newFilesystem(f.t, true).config() }},
		} {
			f := newFilesystem(t, encrypted)
			f.store.set(configKey, tc.config(f))
			f.put(f.info(1))
			f.setAll("a", "b/1")
			f.try("fsinfo and "+tc.what, resume).refused(fsinfoText(resume), asNone(), reqConfig, reqRoot, reqHeadFsinfo)
		}
	})
}

// TestJudgeDataWithoutConfig covers test 16 of ADR 0067 §13 for the row "fsinfo or a block,
// and no strata-config" of §6. strata asks for strata-config once more.
func TestJudgeDataWithoutConfig(t *testing.T) {
	eachCreation(t, func(t *testing.T, encrypted, resume bool) {
		for _, keys := range [][]string{{fsinfoKey}, {fsinfoKey, "a", "b/1", "m/1"}} {
			f := newEmptyBucket(t, encrypted)
			f.setAll(keys...)
			f.try(fmt.Sprintf("%q", keys), resume).refused(noConfigText, asNone(), reqConfig, reqRoot, reqHeadFsinfo, reqHeadConfig)
		}
		for _, keys := range [][]string{{"b/1"}, {"m/1"}, {"a", "b/1"}, {"a", "m/1"}, {"b/1", "m/1", "z"}} {
			f := newEmptyBucket(t, encrypted)
			f.setAll(keys...)
			f.try(fmt.Sprintf("%q", keys), resume).refused(noConfigText, asNone(), after4(reqHeadConfig)...)
		}
	})
}

// TestJudgeForeignObjects covers test 16 of ADR 0067 §13 for the row "only foreign objects"
// of §6, and for 18 foreign keys that can hide a block.
func TestJudgeForeignObjects(t *testing.T) {
	const odd = "x\"\n\xff"
	long := strings.Repeat("k", 1025)
	eachCreation(t, func(t *testing.T, encrypted, resume bool) {
		for _, tc := range []struct {
			what     string
			keys     []string
			text     string
			requests []string
		}{
			{"one foreign object", []string{"photo.jpg"}, foreignText("photo.jpg"), after4()},
			{"three foreign objects", []string{"z", "c", "k"}, foreignText("c"), after4()},
			{"an odd foreign key", []string{odd}, foreignText(odd), after4()},
			{"a foreign key of 1,025 bytes, which is cut", []string{long}, foreignText(long), after4()},
			{"17 foreign keys", numbered("a", 17), foreignText("a01"), after4()},
			{"18 foreign keys", numbered("a", 18), foreignText("a01"), after4(reqListData, reqListMeta)},
			{"18 foreign keys and b/1", append(numbered("a", 18), "b/1"), noConfigText, after4(reqListData, reqHeadConfig)},
			{"18 foreign keys and m/1", append(numbered("a", 18), "m/1"), noConfigText, after4(reqListData, reqListMeta, reqHeadConfig)},
		} {
			f := newEmptyBucket(t, encrypted)
			f.setAll(tc.keys...)
			f.try(tc.what, resume).refused(tc.text, asNone(), tc.requests...)
		}

		f := newEmptyBucket(t, encrypted)
		f.setAll(append(numbered("a", 18), "b/1")...)
		f.afterRequest(3, func() { f.store.set(configKey, f.config()) })
		f.try("18 foreign keys and b/1, and then a strata-config", resume).
			refused(changedText(configKey), asNone(), after4(reqListData, reqHeadConfig)...)
	})
}

// afterRequest runs do after the request of this number. The first one is 0.
func (f *filesystem) afterRequest(number int, do func()) {
	f.store.hooks(nil, func(n int, _ request) {
		if n == number {
			do()
		}
	})
}

const formatFourConfig = "strata filesystem configuration\nformat 4\n"

// TestJudgeConfiguration covers test 16 of ADR 0067 §13 for a strata-config that is damaged,
// of another format, or does not agree (§6). It is named after request 3, and before the
// foreign object that is there too.
func TestJudgeConfiguration(t *testing.T) {
	eachCreation(t, func(t *testing.T, encrypted, resume bool) {
		type config struct {
			what string
			set  func(f *filesystem, c *try)
			text string
			want check
		}
		body := func(change func(object []byte) []byte) func(f *filesystem, c *try) {
			return func(f *filesystem, _ *try) { f.store.set(configKey, change(f.config())) }
		}
		cases := []config{
			{"without its last byte", body(func(o []byte) []byte { return o[:len(o)-1] }), configDamagedText, is(seal.ErrConfigDamaged)},
			{"of 1,025 bytes", body(func(o []byte) []byte { return append(o, make([]byte, 1025-len(o))...) }),
				configDamagedText, is(seal.ErrConfigDamaged)},
			{"of format 4", body(func([]byte) []byte { return []byte(formatFourConfig) }), ": strata-config: " + formatFour, asFormat(4)},
		}
		if encrypted {
			cases = append(cases,
				config{"and no key", func(_ *filesystem, c *try) { c.o.Encrypted, c.key = false, nil },
					": " + policy.ErrKeyMissing.Error(), is(policy.ErrKeyMissing)},
				config{"and another key", func(f *filesystem, c *try) { c.key = newKey(f.t, randomKey(f.t)) },
					": " + policy.ErrKeyMismatch.Error(), is(policy.ErrKeyMismatch)})
		} else {
			cases = append(cases, config{"and a needless key", func(f *filesystem, c *try) {
				c.o.Encrypted, c.key = true, newKey(f.t, randomKey(f.t))
			}, ": " + policy.ErrKeyNotUsed.Error(), is(policy.ErrKeyNotUsed)})
		}
		for _, tc := range cases {
			f := newFilesystem(t, encrypted)
			f.setAll("a")
			c := f.try("a strata-config "+tc.what, resume)
			tc.set(f, c)
			c.refused(tc.text, tc.want, reqConfig, reqRoot, reqHeadFsinfo)
		}
	})
}

// TestJudgeWithoutAKeyYet covers test 16 of ADR 0067 §13 for --generate-key: Encrypted, a
// nil key and no Resume. No strata-config agrees then (§6), so texts 5 and 10.
func TestJudgeWithoutAKeyYet(t *testing.T) {
	for _, encrypted := range []bool{false, true} {
		text := plainText
		if encrypted {
			text = noKeyText
		}
		noKey := func(f *filesystem, what string) *try {
			c := f.try(fmt.Sprintf("no key yet, encrypted %v, %s", encrypted, what), false)
			c.o.Encrypted, c.key = true, nil
			return c
		}
		three := []string{reqConfig, reqRoot, reqHeadFsinfo}

		f := newFilesystem(t, encrypted)
		noKey(f, "a sound strata-config").refused(text, asNone(), three...)
		f.setAll("a")
		noKey(f, "a sound strata-config and a foreign object").refused(text, asNone(), three...)
		f.store.set(configKey, f.config()[1:])
		noKey(f, "a damaged strata-config").refused(configDamagedText, is(seal.ErrConfigDamaged), three...)
		f.store.set(configKey, []byte(formatFourConfig))
		noKey(f, "a strata-config of format 4").refused(": strata-config: "+formatFour, asFormat(4), three...)
		f.setAll(fsinfoKey)
		noKey(f, "fsinfo").refused(existsText, asNone(), three...)

		noKey(newEmptyBucket(t, encrypted), "nothing").accepted(after4()...)
	}
}

// TestJudgeStartBlocks covers tests 16 and 18 of ADR 0067 §13 for a strata-config that
// agrees, alone and beside start blocks only (§6): texts 1, 2 and 3.
func TestJudgeStartBlocks(t *testing.T) {
	eachCreation(t, func(t *testing.T, encrypted, resume bool) {
		for _, n := range []int{0, 1, 2, 16} {
			f := newFilesystem(t, encrypted)
			requests := after4(f.setBlocks(f.directoryBlocks(n, 1)...)...)
			c := f.try(fmt.Sprintf("strata-config and %d start blocks", n), resume)
			switch {
			case resume:
				c.accepted(requests...)
			case n == 0:
				c.refused(configOnlyText(encrypted), asNone(), requests...)
			default:
				c.refused(startBlocksText(encrypted), asNone(), requests...)
			}
		}
		for _, n := range []int{17, 20} {
			f := newFilesystem(t, encrypted)
			fetches := f.setBlocks(f.directoryBlocks(n, 1)...)
			f.try(fmt.Sprintf("strata-config and %d start blocks", n), resume).refused(manyText, asNone(), after4(fetches[:16]...)...)
		}
	})
}

// TestJudgeKeysThatNameNoStartBlock covers test 18 of ADR 0067 §13 for the keys that get
// text 4 without a fetch (§6).
func TestJudgeKeysThatNameNoStartBlock(t *testing.T) {
	eachCreation(t, func(t *testing.T, encrypted, resume bool) {
		for _, key := range []string{
			"b/1",
			"b/" + strings.Repeat("a", 64),
			"m/z",
			"m/" + strings.Repeat("a", 63),
			"m/" + strings.Repeat("a", 65),
			"m/" + strings.Repeat("A", 64),
			"m/" + strings.Repeat("0", 64),
		} {
			f := newFilesystem(t, encrypted)
			f.setAll(key)
			f.try("the key "+key, resume).refused(blockText(key), asNone(), after4()...)
		}
	})
}

// directoryContent is the vector L1 of ADR 0066 §12, the content of a directory.
const directoryContent = "53444952010000020000000000000000" + "0081018202830380" + "00000000000002bc" + "010161" +
	"0081018202830381" + "0000000000000003" + "05046c696e6b"

// TestJudgeBlocksThatAreNoStartBlock covers test 18 of ADR 0067 §13 for the blocks that get
// text 4 after one fetch (§6).
func TestJudgeBlocksThatAreNoStartBlock(t *testing.T) {
	one := directoryRaw(1, 1)
	newer := one
	newer[60] = 0x10
	start := inodeBlock(map[int]inode.Raw{1: one})
	content, err := hex.DecodeString(directoryContent)
	if err != nil || len(content) != 57 {
		t.Fatalf("the vector L1 has %d bytes, %v, want 57 (ADR 0066 §12)", len(content), err)
	}
	inline, leaf := inlineRaw(2, content[16:]), leafRaw()
	wantSoundDirectory(t, "a directory with two entries in its record", inline)
	wantSoundDirectory(t, "a directory with a leaf", leaf)

	// sealed is a block of the inode file with this plaintext.
	sealed := func(plaintext []byte) func(f *filesystem) blockObject {
		return func(f *filesystem) blockObject { return f.blockOf(seal.KindInodeFile, plaintext) }
	}
	// stored is a start block whose body was changed.
	stored := func(change func(body []byte) []byte) func(f *filesystem) blockObject {
		return func(f *filesystem) blockObject {
			b := f.blockOf(seal.KindInodeFile, start)
			b.body = change(bytes.Clone(b.body))
			return b
		}
	}
	dirent := func(plaintext []byte) func(f *filesystem) blockObject {
		return func(f *filesystem) blockObject { return f.blockOf(seal.KindDirent, plaintext) }
	}

	eachCreation(t, func(t *testing.T, encrypted, resume bool) {
		for _, tc := range []struct {
			what string
			make func(f *filesystem) blockObject
		}{
			{"change 2", func(f *filesystem) blockObject { return f.directoryBlock(1, 2) }},
			{"change 1 and two entries in the record", sealed(inodeBlock(map[int]inode.Raw{1: inline}))},
			{"change 1 and a leaf of entries", sealed(inodeBlock(map[int]inode.Raw{1: leaf}))},
			{"a newer record 1", sealed(inodeBlock(map[int]inode.Raw{1: newer}))},
			{"a second record at 255", sealed(inodeBlock(map[int]inode.Raw{1: one, 255: emptyFileRaw()}))},
			{"a record 0", sealed(inodeBlock(map[int]inode.Raw{0: emptyFileRaw(), 1: one}))},
			{"a regular file as record 1", sealed(inodeBlock(map[int]inode.Raw{1: emptyFileRaw()}))},
			{"a free record 1", sealed(inodeBlock(nil))},
			{"65,535 bytes", sealed(start[:65_535])},
			{"no bytes", stored(func([]byte) []byte { return []byte{} })},
			{"a changed bit", stored(lastBitChanged)},
			{"a byte too many", stored(func(body []byte) []byte { return append(body, 0) })},
			// With only the first byte changed, the block is damaged. With another one too, it is
			// newer (ADR 0073 §5).
			{"a block version that strata does not know, and a sound rest", stored(func(body []byte) []byte {
				body[0] = 4
				return body
			})},
			{"a block version that strata does not know", stored(func(body []byte) []byte {
				body[0] = 4
				return lastBitChanged(body)
			})},
			// 1 in a plain filesystem, and 0 in an encrypted one. Neither can hold it (ADR 0073 §5).
			{"the block version of the other mode", stored(func(body []byte) []byte {
				body[0] ^= 1
				return body
			})},
			{"the content of a directory", dirent(content)},
		} {
			f := newFilesystem(t, encrypted)
			b := tc.make(f)
			f.try("a block with "+tc.what, resume).refused(blockText(b.key), asNone(), after4(f.setBlocks(b)...)...)
		}

		// In a plain filesystem the kind enters neither the name nor the body.
		f := newFilesystem(t, encrypted)
		b := f.blockOf(seal.KindDirent, start)
		requests := after4(f.setBlocks(b)...)
		c := f.try("a start block sealed as a directory", resume)
		switch {
		case encrypted:
			c.refused(blockText(b.key), asNone(), requests...)
		case resume:
			c.accepted(requests...)
		default:
			c.refused(startBlocksText(encrypted), asNone(), requests...)
		}
	})
}

// TestJudgeUsedDirectories covers test 18 of ADR 0067 §13: the first 16 blocks are read
// before text 3, so a filesystem that was used gets text 4 (§6).
func TestJudgeUsedDirectories(t *testing.T) {
	eachCreation(t, func(t *testing.T, encrypted, resume bool) {
		f := newFilesystem(t, encrypted)
		used := f.directoryBlocks(17, 2)
		fetches := f.setBlocks(used...)
		f.try("17 used directories", resume).refused(blockText(used[0].key), asNone(), after4(fetches[0])...)

		f = newFilesystem(t, encrypted)
		blocks := f.blocksAround(15, 1)
		fetches = f.setBlocks(blocks...)
		f.try("a used directory as the 16th block", resume).refused(blockText(blocks[15].key), asNone(), after4(fetches[:16]...)...)

		f = newFilesystem(t, encrypted)
		fetches = f.setBlocks(f.blocksAround(16, 0)...)
		f.try("a used directory as the 17th block", resume).refused(manyText, asNone(), after4(fetches[:16]...)...)
	})
}

// TestJudgeNamesTheFirstKey covers tests 16 and 18 of ADR 0067 §13: the first key of the
// listing that makes strata refuse is named (§6).
func TestJudgeNamesTheFirstKey(t *testing.T) {
	long := strings.Repeat("k", 1025)
	eachCreation(t, func(t *testing.T, encrypted, resume bool) {
		for _, tc := range []struct {
			blocks  int
			keys    []string
			text    string
			fetches int
		}{
			{2, []string{"a"}, besideText("a"), 0},
			{2, []string{"z"}, besideText("z"), 2},
			{2, []string{"a", "b/1"}, besideText("a"), 0},
			{2, []string{"b/1", "z"}, blockText("b/1"), 0},
			// The form of a key comes before the number of start blocks.
			{16, []string{"z"}, besideText("z"), 16},
			{16, []string{"m/z"}, blockText("m/z"), 16},
			// A key of more than 1,024 bytes is cut in the text (§7).
			{0, []string{long}, besideText(long), 0},
		} {
			f := newFilesystem(t, encrypted)
			fetches := f.setBlocks(f.directoryBlocks(tc.blocks, 1)...)
			f.setAll(tc.keys...)
			f.try(fmt.Sprintf("%d start blocks and %q", tc.blocks, tc.keys), resume).
				refused(tc.text, asNone(), after4(fetches[:tc.fetches]...)...)
		}
	})
}

// TestJudgeWhenAnObjectAppears covers test 16 of ADR 0067 §13 for text 11: an object that
// an earlier request did not find is there.
func TestJudgeWhenAnObjectAppears(t *testing.T) {
	eachCreation(t, func(t *testing.T, encrypted, resume bool) {
		f := newEmptyBucket(t, encrypted)
		f.afterRequest(0, func() {
			f.store.set(configKey, f.config())
			f.setAll(fsinfoKey)
		})
		f.try("strata-config and fsinfo appear after request 1", resume).
			refused(changedText(configKey), asNone(), reqConfig, reqRoot, reqHeadFsinfo, reqHeadConfig)

		f = newEmptyBucket(t, encrypted)
		f.afterRequest(2, func() {
			f.store.set(configKey, f.config())
			f.setAll("b/1")
		})
		f.try("strata-config and a block appear after request 3", resume).refused(changedText(configKey), asNone(), after4()...)

		f = newEmptyBucket(t, encrypted)
		f.afterRequest(2, func() {
			f.store.set(configKey, f.config())
			f.setAll(numbered("b/", 18)...)
		})
		f.try("strata-config and 18 blocks appear after request 3", resume).
			refused(changedText(configKey), asNone(), after4(reqHeadConfig)...)

		for _, key := range []string{rootKey, fsinfoKey} {
			for _, config := range []bool{false, true} {
				for _, foreign := range []bool{false, true} {
					f := newFilesystem(t, encrypted)
					if !config {
						f.store.remove(configKey)
					}
					if foreign {
						f.setAll("a")
					}
					f.afterRequest(2, func() { f.setAll(key) })
					f.try(fmt.Sprintf("%s appears after request 3, strata-config %v, a foreign object %v", key, config, foreign), resume).
						refused(changedText(key), asNone(), after4()...)
				}
			}
		}
	})
}

// TestJudgeWhenTheConfigurationDisappears covers tests 16 and 18 of ADR 0067 §13: without
// strata-config in the listing, strata neither accepts nor compares the chunk size (§6).
func TestJudgeWhenTheConfigurationDisappears(t *testing.T) {
	eachCreation(t, func(t *testing.T, encrypted, resume bool) {
		for _, maxChunk := range []uint32{0, 4 << 20} {
			for _, blocks := range []int{0, 1} {
				f := newFilesystem(t, encrypted)
				fetches := f.setBlocks(f.directoryBlocks(blocks, 1)...)
				f.afterRequest(0, func() { f.store.remove(configKey) })
				c := f.try(fmt.Sprintf("strata-config disappears beside %d start blocks, with a chunk size of %d", blocks, maxChunk), resume)
				c.o.MaxChunk = maxChunk
				c.refused(changedText(configKey), asNone(), after4(fetches...)...)
			}
		}
		f := newFilesystem(t, encrypted)
		f.setAll("a")
		f.afterRequest(0, func() { f.store.remove(configKey) })
		f.try("strata-config disappears beside a foreign object", resume).refused(besideText("a"), asNone(), after4()...)
	})
}

// ghostStore lists a key that no read finds.
type ghostStore struct {
	*fakeStore
	ghost string
}

func (s ghostStore) List(ctx context.Context, prefix, after string, max int) ([]store.ObjectInfo, error) {
	infos, err := s.fakeStore.List(ctx, prefix, after, max)
	if err != nil {
		return nil, err
	}
	if strings.HasPrefix(s.ghost, prefix) && s.ghost > after {
		infos = append(infos, store.ObjectInfo{Key: s.ghost, Size: 1})
		slices.SortFunc(infos, func(a, b store.ObjectInfo) int { return strings.Compare(a.Key, b.Key) })
	}
	if max > 0 && len(infos) > max {
		infos = infos[:max]
	}
	return infos, nil
}

// TestJudgeAKeyThatNoReadFinds covers tests 16 and 18 of ADR 0067 §13: text 11, at every
// run.
func TestJudgeAKeyThatNoReadFinds(t *testing.T) {
	eachCreation(t, func(t *testing.T, encrypted, resume bool) {
		for _, key := range []string{configKey, rootKey, fsinfoKey} {
			f := newFilesystem(t, encrypted)
			if key == configKey {
				f.store.remove(configKey)
			}
			c := f.try("only a listing finds "+key, resume)
			c.o.Objects = ghostStore{f.store, key}
			for range 2 {
				c.refused(changedText(key), asNone(), after4()...)
			}
		}

		// A directory lists a symbolic link that leads nowhere.
		dir := t.TempDir()
		if err := os.Symlink(filepath.Join(dir, "nowhere"), filepath.Join(dir, fsinfoKey)); err != nil {
			t.Fatalf("a symbolic link for this test: %v", err)
		}
		local, err := store.OpenLocal(dir)
		if err != nil {
			t.Fatalf("OpenLocal of a directory: %v, want nil (ADR 0036 §3)", err)
		}
		c := newFilesystem(t, encrypted).try("a link that leads nowhere", resume)
		c.o.Objects = local
		c.b = "local:" + dir
		for range 2 {
			c.refused(changedText(fsinfoKey), asNone())
		}
	})
}

// TestJudgeAStartBlockThatIsGone covers tests 16 and 18 of ADR 0067 §13: text 11 for a block
// that the listing gave and the fetch does not find.
func TestJudgeAStartBlockThatIsGone(t *testing.T) {
	eachCreation(t, func(t *testing.T, encrypted, resume bool) {
		for at := range 2 {
			f := newFilesystem(t, encrypted)
			blocks := f.directoryBlocks(2, 1)
			requests := after4(f.setBlocks(blocks...)[:at+1]...)
			f.afterRequest(3, func() { f.store.remove(blocks[at].key) })
			f.try(fmt.Sprintf("start block %d is removed after the listing", at+1), resume).
				refused(changedText(blocks[at].key), asNone(), requests...)

			f = newFilesystem(t, encrypted)
			blocks = f.directoryBlocks(2, 1)
			requests = after4(f.setBlocks(blocks...)[:at+1]...)
			f.store.scriptRead(4+at, readScript{err: err404})
			f.try(fmt.Sprintf("the fetch of start block %d gives 404", at+1), resume).
				refused(changedText(blocks[at].key), asNone(), requests...)
		}
	})
}

// TestJudgeTheChunkSize covers test 16 of ADR 0067 §13 for text 9, which comes last but for
// text 23, and only with --resume (§6).
func TestJudgeTheChunkSize(t *testing.T) {
	const other uint32 = 4 << 20
	for _, encrypted := range []bool{false, true} {
		for _, size := range []uint32{0, maxChunk} {
			c := newFilesystem(t, encrypted).try(fmt.Sprintf("a chunk size of %d", size), true)
			c.o.MaxChunk = size
			c.accepted(after4()...)
		}

		// The size is compared with strata-config, and not with the default of 1 MiB.
		for _, size := range []uint32{0, other, maxChunk} {
			f := newFilesystem(t, encrypted)
			f.useChunk(other)
			c := f.try(fmt.Sprintf("a strata-config of 4 MiB, and a chunk size of %d", size), true)
			c.o.MaxChunk = size
			if size == maxChunk {
				c.refused(chunkText(other, maxChunk), asNone(), after4()...)
			} else {
				c.accepted(after4()...)
			}
		}

		// Without --resume, texts 1 and 2 stay.
		for blocks, text := range []string{configOnlyText(encrypted), startBlocksText(encrypted)} {
			f := newFilesystem(t, encrypted)
			fetches := f.setBlocks(f.directoryBlocks(blocks, 1)...)
			c := f.try(fmt.Sprintf("another chunk size without --resume, and %d start blocks", blocks), false)
			c.o.MaxChunk = other
			c.refused(text, asNone(), after4(fetches...)...)
		}

		for _, tc := range []struct {
			what string
			set  func(f *filesystem) (text string, requests []string)
		}{
			{"strata-config alone", func(*filesystem) (string, []string) { return chunkText(maxChunk, other), after4() }},
			{"a start block", func(f *filesystem) (string, []string) {
				return chunkText(maxChunk, other), after4(f.setBlocks(f.directoryBlock(1, 1))...)
			}},
			{"a foreign object", func(f *filesystem) (string, []string) {
				f.setAll("a")
				return besideText("a"), after4()
			}},
			{"a bad block", func(f *filesystem) (string, []string) {
				b := f.directoryBlock(1, 2)
				return blockText(b.key), after4(f.setBlocks(b)...)
			}},
			{"17 start blocks", func(f *filesystem) (string, []string) {
				return manyText, after4(f.setBlocks(f.directoryBlocks(17, 1)...)[:16]...)
			}},
			{"fsinfo", func(f *filesystem) (string, []string) {
				f.setAll(fsinfoKey)
				return finishedText, []string{reqConfig, reqRoot, reqHeadFsinfo}
			}},
		} {
			f := newFilesystem(t, encrypted)
			text, requests := tc.set(f)
			c := f.try("another chunk size, and "+tc.what, true)
			c.o.MaxChunk = other
			c.refused(text, asNone(), requests...)
		}
	}
}

// TestJudgeTheCompression covers test 16 of ADR 0067 §13 for text 23, which comes last of all,
// after text 9, and only with --resume (§6; ADR 0073 §14).
func TestJudgeTheCompression(t *testing.T) {
	const otherChunk uint32 = 4 << 20
	none, deflate := seal.CompressionNone, seal.CompressionDeflate
	for _, encrypted := range []bool{false, true} {
		for _, pair := range []struct {
			has, other         seal.Compression
			hasWord, otherWord string
		}{
			{none, deflate, "none", "deflate"},
			{deflate, none, "deflate", "none"},
		} {
			name := fmt.Sprintf("encrypted %v, a strata-config of %s", encrypted, pair.hasWord)
			start := func() *filesystem {
				f := newFilesystem(t, encrypted)
				f.useChunkAndCompression(maxChunk, pair.has)
				return f
			}
			differs := compressionText(pair.hasWord, pair.otherWord)

			// Each bucket is judged with 0, with the word of strata-config, with the other word,
			// and with 3, which differs from every word. The requests are the same. text is
			// empty if only the word can be wrong.
			for _, tc := range []struct {
				what string
				set  func(f *filesystem) (text string, requests []string)
			}{
				{"strata-config alone", func(*filesystem) (string, []string) { return "", after4() }},
				{"a start block", func(f *filesystem) (string, []string) {
					return "", after4(f.setBlocks(f.directoryBlock(1, 1))...)
				}},
				{"16 start blocks", func(f *filesystem) (string, []string) {
					return "", after4(f.setBlocks(f.directoryBlocks(16, 1)...)...)
				}},
				{"a foreign object", func(f *filesystem) (string, []string) {
					f.setAll("a")
					return besideText("a"), after4()
				}},
				{"a bad block", func(f *filesystem) (string, []string) {
					b := f.directoryBlock(1, 2)
					return blockText(b.key), after4(f.setBlocks(b)...)
				}},
				{"17 start blocks", func(f *filesystem) (string, []string) {
					return manyText, after4(f.setBlocks(f.directoryBlocks(17, 1)...)[:16]...)
				}},
				{"fsinfo", func(f *filesystem) (string, []string) {
					f.setAll(fsinfoKey)
					return finishedText, []string{reqConfig, reqRoot, reqHeadFsinfo}
				}},
				{"a strata-config that disappears", func(f *filesystem) (string, []string) {
					f.afterRequest(0, func() { f.store.remove(configKey) })
					return changedText(configKey), after4()
				}},
			} {
				for _, given := range []seal.Compression{0, pair.has, pair.other, 3} {
					f := start()
					text, requests := tc.set(f)
					c := f.try(fmt.Sprintf("%s, Compression(%d), and %s", name, uint8(given), tc.what), true)
					c.o.Compression = given
					if text == "" && given == pair.other {
						text = differs
					}
					if text == "" && given == 3 {
						text = compressionText(pair.hasWord, "compression(3)")
					}
					if text == "" {
						c.accepted(requests...)
					} else {
						c.refused(text, asNone(), requests...)
					}
				}
			}

			// The chunk size is judged first. An equal one is no reason.
			c := start().try(name+", another chunk size and the other word", true)
			c.o.MaxChunk, c.o.Compression = otherChunk, pair.other
			c.refused(chunkText(maxChunk, otherChunk), asNone(), after4()...)
			c = start().try(name+", the same chunk size and the other word", true)
			c.o.MaxChunk, c.o.Compression = maxChunk, pair.other
			c.refused(differs, asNone(), after4()...)

			// Without --resume, texts 1 and 2 stay.
			for blocks, text := range []string{configOnlyText(encrypted), startBlocksText(encrypted)} {
				f := start()
				fetches := f.setBlocks(f.directoryBlocks(blocks, 1)...)
				c := f.try(fmt.Sprintf("%s, the other word without --resume, and %d start blocks", name, blocks), false)
				c.o.Compression = pair.other
				c.refused(text, asNone(), after4(fetches...)...)
			}
		}
	}
}

// creationChains are buckets with the requests that JudgeCreation makes of them.
var creationChains = []struct {
	what string
	set  func(f *filesystem) (requests []string)
}{
	{"an empty bucket", func(f *filesystem) []string {
		f.store.remove(configKey)
		return after4()
	}},
	{"fsinfo alone", func(f *filesystem) []string {
		f.store.remove(configKey)
		f.setAll(fsinfoKey)
		return []string{reqConfig, reqRoot, reqHeadFsinfo, reqHeadConfig}
	}},
	{"strata-config and 2 start blocks", func(f *filesystem) []string {
		return after4(f.setBlocks(f.directoryBlocks(2, 1)...)...)
	}},
	{"18 foreign keys and m/1", func(f *filesystem) []string {
		f.store.remove(configKey)
		f.setAll(append(numbered("a", 18), "m/1")...)
		return after4(reqListData, reqListMeta, reqHeadConfig)
	}},
}

// failedText is the text of ADR 0067 §7 for a request that gave err.
func failedText(t *testing.T, req string, err error) string {
	t.Helper()
	var verb, key string
	if _, scanErr := fmt.Sscanf(req, "%s %q", &verb, &key); scanErr != nil {
		t.Fatalf("the request %s of this test: %v", req, scanErr)
	}
	if verb == verbList {
		return ": the objects cannot be listed: " + err.Error()
	}
	return ": " + key + " cannot be read: " + err.Error()
}

// TestJudgeStopsAtARequestThatFails covers "a failed request ends the judgement" of ADR 0067
// §6, for test 16 of §13. Each request in turn fails, or finds a context that has ended.
func TestJudgeStopsAtARequestThatFails(t *testing.T) {
	eachCreation(t, func(t *testing.T, encrypted, resume bool) {
		for _, chain := range creationChains {
			for n := 0; ; n++ {
				f := newFilesystem(t, encrypted)
				requests := chain.set(f)
				if n == len(requests) {
					break
				}
				what, req := fmt.Sprintf("%s, request %d", chain.what, n+1), requests[n]
				f.store.scriptRead(n, readScript{err: errFailed})
				f.try(what+" fails", resume).refused(failedText(t, req, errFailed), is(errFailed), requests[:n+1]...)

				f = newFilesystem(t, encrypted)
				requests = chain.set(f)
				req = requests[n]
				c := f.try(what+" finds an ended context", resume)
				ctx, cancel := context.WithCancel(f.ctx)
				c.ctx = ctx
				f.store.hooks(func(at int, _ request) {
					if at == n {
						cancel()
					}
				}, nil)
				c.refused(failedText(t, req, context.Canceled), is(context.Canceled), requests[:n+1]...)
				cancel()
			}
		}
	})
}

// quietContext ends without telling anyone: Done never fires, and only Err says it. So a
// fetch that waits for Done gives its block.
type quietContext struct {
	context.Context
	ended atomic.Bool
}

func (c *quietContext) Done() <-chan struct{} { return nil }

func (c *quietContext) Err() error {
	if c.ended.Load() {
		return context.Canceled
	}
	return nil
}

// TestJudgeLooksAtTheContextAfterAFetch covers "an ended context, which strata also looks at
// after each fetch" of ADR 0067 §6, for test 16 of §13. The fetch itself succeeds.
func TestJudgeLooksAtTheContextAfterAFetch(t *testing.T) {
	eachCreation(t, func(t *testing.T, encrypted, resume bool) {
		f := newFilesystem(t, encrypted)
		b := f.directoryBlock(1, 1)
		requests := after4(f.setBlocks(b)...)
		ctx := &quietContext{Context: f.ctx}
		f.afterRequest(4, func() { ctx.ended.Store(true) })
		c := f.try("the context ends after the fetch of a start block", resume)
		c.ctx = ctx
		c.refused(failedText(t, f.fetch(b.key), context.Canceled), is(context.Canceled), requests...)
	})
}

// TestJudgeLeavesNoRequestBehind covers ADR 0067 §6 and §12: no request outlives the
// judgement. The fetch goes on for a while after its context has ended.
func TestJudgeLeavesNoRequestBehind(t *testing.T) {
	f := newFilesystem(t, false)
	b := f.directoryBlock(1, 1)
	requests := after4(f.setBlocks(b)...)
	ctx, cancel := context.WithCancel(f.ctx)
	defer cancel()
	var ended atomic.Bool
	f.store.hooks(func(n int, _ request) {
		if n == 4 {
			cancel()
			time.Sleep(100 * time.Millisecond)
			ended.Store(true)
		}
	}, nil)
	c := f.try("a fetch that is slow to end", true)
	c.ctx = ctx
	c.refused(failedText(t, f.fetch(b.key), context.Canceled), is(context.Canceled), requests...)
	if !ended.Load() {
		t.Error("JudgeCreation returned while its fetch was still running, want no request that outlives it (ADR 0067 §6, §12)")
	}
}

// TestJudgeAListingThatIsNotFound covers "a listing that gives not found is a bucket that
// does not exist" of ADR 0067 §6, for test 16 of §13. The text advises no creation.
func TestJudgeAListingThatIsNotFound(t *testing.T) {
	if strings.Contains(listNotFoundText, "strata create") {
		t.Fatal("the text of this test advises to create a filesystem (ADR 0067 §7)")
	}
	eachCreation(t, func(t *testing.T, encrypted, resume bool) {
		f := newFilesystem(t, encrypted)
		f.store.vanish()
		f.try("a bucket that does not exist", resume).refused(listNotFoundText, is(store.ErrNotFound), after4()...)

		all := after4(reqListData, reqListMeta)
		for n := 3; n < len(all); n++ {
			f := newEmptyBucket(t, encrypted)
			f.setAll(append(numbered("a", 18), "m/1")...)
			f.store.scriptRead(n, readScript{err: err404})
			f.try(all[n]+" gives not found", resume).refused(listNotFoundText, is(store.ErrNotFound), all[:n+1]...)
		}
	})
}

// TestJudgeArguments covers ADR 0067 §12 and test 16 of §13: a wrong argument gives its
// error as it is, without a request. nil Objects are judged before the key.
func TestJudgeArguments(t *testing.T) {
	for _, tc := range []struct {
		what   string
		resume bool
		change func(c *try)
		want   error
	}{
		{"nil Objects", false, func(c *try) { c.o.Objects = nil }, volume.ErrInvalid},
		{"a key without Encrypted", false, func(c *try) { c.o.Encrypted = false }, volume.ErrInvalid},
		{"a key without Encrypted, with Resume", true, func(c *try) { c.o.Encrypted = false }, volume.ErrInvalid},
		{"Encrypted, Resume and a nil key", true, func(c *try) { c.key = nil }, seal.ErrNoKey},
		{"nil Objects, and a key without Encrypted", false, func(c *try) { c.o.Objects, c.o.Encrypted = nil, false }, volume.ErrInvalid},
		{"nil Objects, Encrypted, Resume and a nil key", true, func(c *try) { c.o.Objects, c.key = nil, nil }, volume.ErrInvalid},
	} {
		c := newFilesystem(t, true).try(tc.what, tc.resume)
		tc.change(c)
		c.f.store.begin()
		got, err := volume.JudgeCreation(c.ctx, c.o, c.key)
		if got != nil || err != tc.want {
			t.Errorf("%s: JudgeCreation gives a Creation: %v, and the error %v, want none and %q itself (ADR 0067 §12)", tc.what, got != nil, err, tc.want)
		}
		c.wantRequests(nil)
	}
}
