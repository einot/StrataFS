package point

// Two measurements that somebody runs by hand, part P6a of ADR 0068, stage 3. Their results go into To measure of
// the ADR:
//
//	go test -run '^$' -bench 'LetGo|RoomClosed' -benchtime 1x ./internal/point
//
// Spec: ADR 0068 §4 (step 6), §8 and §14, test 13.

import (
	"context"
	"math"
	"testing"
	"time"

	"strata/internal/change"
	"strata/internal/inode"
)

// testMillion is a directory of 10^6 entries with names of 20 bytes. Its leaves are more than half full.
var testMillion = testWide{leaves: 1024, entries: 977, size: 20}

// testOpenFull is a filesystem with these files and with the largest B of the default --max-dirty.
func testOpenFull(b *testing.B, files func(blocks *testBlocks) []testFile) *testFS {
	b.Helper()
	blocks := testNewBlocks(testNewDisk(b))
	fs := testStockedOn(b, blocks, testMiB, files(blocks)...)
	fs.hasher = testSpreadHasher{}
	fs.clock.isIdle = true
	fs.open(nil)
	fs.grow(128 * testMiB)
	return fs
}

// testLargeDirectory is the directory testMillion, with all its leaves.
func testLargeDirectory(b *testing.B) func(blocks *testBlocks) []testFile {
	return func(blocks *testBlocks) []testFile {
		return []testFile{{n: testAt(0, 2), isDir: true, root: testMillion.store(b, blocks, testMillion.leaves)}}
	}
}

// builtFor is what build makes of z, whose blocks are then in the store.
func (fs *testFS) builtFor(z *change.Sealed) built {
	fs.t.Helper()
	made, err := fs.p.build(context.Background(), z)
	if err != nil {
		fs.t.Fatalf("build = %v, want nil (ADR 0068 §14, test 2)", err)
	}
	fs.blocks.put(made.blocks)
	return made
}

// BenchmarkLetGo measures the longest hold of LetGo (ADR 0068 §14, test 13): 400 names scattered over 10^6
// entries are stored, and during the point other names in the same leaves change.
func BenchmarkLetGo(b *testing.B) {
	const changed = 400
	for range b.N {
		fs := testOpenFull(b, testLargeDirectory(b))
		fs.scatter(testAt(0, 2), testMillion, 0, changed, 0)
		z := fs.seal()
		fs.scatter(testAt(0, 2), testMillion, 0, changed, 1)
		made := fs.builtFor(z)

		fs.p.budget.SetSpace(0)
		fs.p.sets.End(z, made.root, made.blocks)
		var longest, all time.Duration
		calls := 0
		for hasMore := true; hasMore; calls++ {
			start := time.Now()
			hasMore = fs.p.sets.LetGo()
			took := time.Since(start)
			longest, all = max(longest, took), all+took
		}
		fs.p.budget.SetSpace(math.MaxInt64)
		b.ReportMetric(float64(longest)/float64(time.Millisecond), "ms/longest")
		b.ReportMetric(float64(all)/float64(time.Millisecond), "ms/all")
		b.ReportMetric(float64(calls), "calls")
	}
}

// BenchmarkRoomClosed measures how long no call gets room at the end of a point of a full set of 128 MiB (ADR
// 0068 §14, test 13). During the point, the same places change again.
func BenchmarkRoomClosed(b *testing.B) {
	const (
		full   = 120 * testMiB // with a room of 2 MiB beside it, that is all that fits in B
		blocks = 240           // of the inode file
	)
	first := testAt(0, 2)
	for _, bc := range []struct {
		name  string
		files func(b *testing.B) func(blocks *testBlocks) []testFile
		most  int // how many steps there are
		step  func(fs *testFS, i, round int)
	}{
		{"names", testLargeDirectory, testMillion.leaves / 4, func(fs *testFS, i, round int) {
			fs.scatter(first, testMillion, 4*i, 4, round)
		}},
		{"records", func(*testing.B) func(*testBlocks) []testFile {
			return func(*testBlocks) []testFile { return testFiles(1, 0, blocks*inode.PerBlock) }
		}, blocks, func(fs *testFS, i, _ int) {
			fs.call(testMiB, testAll(inode.PerBlock, func(k int, s *change.Step) error { return testChmod(testAt(1+uint64(i), uint64(k)))(s) }))
		}},
		{"chunks", func(*testing.B) func(*testBlocks) []testFile {
			return func(*testBlocks) []testFile { return []testFile{{n: first}} }
		}, 1000, func(fs *testFS, i, round int) {
			fs.call(2*testMiB, func(s *change.Step) error {
				return s.Write(first, uint64(i)*testMiB, testNoise()[8*(1000*round+i):][:testMiB])
			})
		}},
	} {
		b.Run(bc.name, func(b *testing.B) {
			for range b.N {
				fs := testOpenFull(b, bc.files(b))
				count := 0
				for ; count < bc.most && fs.live() < full; count++ {
					bc.step(fs, count, 0)
				}
				z := fs.seal()
				for i := 0; i < count && fs.live() < full; i++ {
					bc.step(fs, i, 1)
				}
				made := fs.builtFor(z)
				live, sealed, _ := fs.p.budget.Amounts()

				start := time.Now()
				fs.p.budget.SetSpace(0)
				fs.p.sets.End(z, made.root, made.blocks)
				fs.letGo()
				fs.p.budget.SetSpace(math.MaxInt64)
				took := time.Since(start)
				b.ReportMetric(float64(took)/float64(time.Millisecond), "ms/closed")
				b.ReportMetric(float64(sealed)/testMiB, "MiB/sealed")
				b.ReportMetric(float64(live)/testMiB, "MiB/live")
			}
		})
	}
}
