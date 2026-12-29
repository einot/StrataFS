package volume_test

// Tests 16 and 21 of ADR 0067 §13, the rows from part K9d of ADR 0069: a bucket without root
// that holds a key of format 2, which begins with chunks/ or snapshots/. Open and
// JudgeCreation name such a key before every other foreign key, and make no more requests
// than for any other foreign object (ADR 0067 §6 and §7, ADR 0069 §20).

import (
	"fmt"
	"strings"
	"testing"
)

const (
	oldChunk    = "chunks/ab"
	oldSnapshot = "snapshots/00000000000000000003-ab.json.gz"
)

// lostRootText is the text of ADR 0067 §7 for a key of format 2, after the name of the store.
func lostRootText(key string) string {
	return " holds " + quotedKey(key) + ", a key that strata used in bucket format 2, but no root; do not empty this bucket: it can be a filesystem that lost its object root; restore root from a backup or an older version"
}

// oldBucket is a bucket with some keys, and what Open and JudgeCreation say of it. config
// says that a strata-config that agrees is there too.
type oldBucket struct {
	what string
	keys []string
	text func(config bool) string

	// opens is how many of the six requests Open makes.
	opens int

	judged func(config bool) []string

	// bare says that the row is only for a bucket without strata-config.
	bare bool
}

func oldBuckets() []oldBucket {
	old := func(key string) func(bool) string {
		return func(bool) string { return lostRootText(key) }
	}
	foreign := func(key string) func(bool) string {
		return func(config bool) string {
			if config {
				return besideText(key)
			}
			return foreignText(key)
		}
	}
	always := func(text string) func(bool) string {
		return func(bool) string { return text }
	}
	four := func(bool) []string { return after4() }

	// With 18 foreign keys in the listing and no strata-config, a block can be hidden.
	full := func(config bool) []string {
		if config {
			return after4()
		}
		return after4(reqListData, reqListMeta)
	}
	long := "chunks/" + strings.Repeat("k", 1100)

	return []oldBucket{
		{"a chunk", []string{oldChunk}, old(oldChunk), 6, four, false},
		{"a snapshot", []string{oldSnapshot}, old(oldSnapshot), 6, four, false},
		{"a chunk and a snapshot", []string{oldSnapshot, oldChunk}, old(oldChunk), 6, four, false},
		{".DS_Store and a chunk", []string{".DS_Store", oldChunk}, old(oldChunk), 6, four, false},
		{".DS_Store and a snapshot", []string{".DS_Store", oldSnapshot}, old(oldSnapshot), 6, four, false},
		{"chunks.txt and a chunk", []string{"chunks.txt", oldChunk}, old(oldChunk), 6, four, false},
		{"chunks.txt alone", []string{"chunks.txt"}, foreign("chunks.txt"), 6, four, false},
		{"snapshot/a alone", []string{"snapshot/a"}, foreign("snapshot/a"), 6, four, false},
		{"chunks alone", []string{"chunks"}, foreign("chunks"), 6, four, false},
		{"17 foreign keys and a chunk", append(numbered("a", 17), oldChunk), old(oldChunk), 6, full, false},
		{"18 foreign keys and a chunk", append(numbered("a", 18), oldChunk), foreign("a01"), 6, full, false},
		{"a long key", []string{long}, old(long), 6, four, false},
		{"root and a chunk", []string{rootKey, oldChunk}, always(formatTwoAll), 2,
			func(bool) []string { return []string{reqConfig, reqRoot} }, false},
		{"a chunk and b/1", []string{oldChunk, "b/1"}, always(noConfigText), 4,
			func(bool) []string { return after4(reqHeadConfig) }, true},
	}
}

// eachOldBucket runs a test for each row, without and with a strata-config that agrees.
func eachOldBucket(run func(b oldBucket, config bool, what string)) {
	for _, b := range oldBuckets() {
		for _, config := range []bool{false, true} {
			if config && b.bare {
				continue
			}
			run(b, config, fmt.Sprintf("%s, strata-config %v", b.what, config))
		}
	}
}

// oldFilesystem is a filesystem in a bucket of this row.
func oldFilesystem(t *testing.T, encrypted bool, b oldBucket, config bool) *filesystem {
	t.Helper()
	f := newFilesystem(t, encrypted)
	if !config {
		f.store.remove(configKey)
	}
	f.setAll(b.keys...)
	return f
}

// TestOpenNamesAKeyOfFormatTwo covers test 21 of ADR 0067 §13 for Open.
func TestOpenNamesAKeyOfFormatTwo(t *testing.T) {
	each(t, allModes, func(t *testing.T, encrypted bool, m mode) {
		eachOldBucket(func(b oldBucket, config bool, what string) {
			requests := []string{reqConfig, reqRoot, reqHeadFsinfo, reqListData, reqListMeta, reqListAll}
			if config {
				requests[2] = reqFsinfo
			}
			f := oldFilesystem(t, encrypted, b, config)
			f.wantRefused(f.ctx, what, m, theName+b.text(config), asNone(), requests[:b.opens]...)
		})
	})
}

// TestJudgeNamesAKeyOfFormatTwo covers test 16 of ADR 0067 §13 for JudgeCreation.
func TestJudgeNamesAKeyOfFormatTwo(t *testing.T) {
	eachCreation(t, func(t *testing.T, encrypted, resume bool) {
		eachOldBucket(func(b oldBucket, config bool, what string) {
			f := oldFilesystem(t, encrypted, b, config)
			f.try(what, resume).refused(b.text(config), asNone(), b.judged(config)...)
		})
	})
}

// TestJudgeNamesAKeyOfFormatTwoBesideStartBlocks covers tests 16 and 21 of ADR 0067 §13: the
// key of format 2 is named wherever it is in the listing, and the point at which strata
// refuses does not move (§6).
func TestJudgeNamesAKeyOfFormatTwoBesideStartBlocks(t *testing.T) {
	eachCreation(t, func(t *testing.T, encrypted, resume bool) {
		for _, tc := range []struct {
			keys    []string
			named   string
			fetches int
		}{
			{[]string{"a", "snapshots/a"}, "snapshots/a", 0},
			{[]string{"snapshots/a"}, "snapshots/a", 2},
			{[]string{oldChunk}, oldChunk, 0},
		} {
			f := newFilesystem(t, encrypted)
			fetches := f.setBlocks(f.directoryBlocks(2, 1)...)
			f.setAll(tc.keys...)
			f.try(fmt.Sprintf("2 start blocks and %q", tc.keys), resume).
				refused(lostRootText(tc.named), asNone(), after4(fetches[:tc.fetches]...)...)
		}
	})
}
