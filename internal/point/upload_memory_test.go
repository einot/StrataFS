package point

// The memory of Put, part P6b of ADR 0068.
//
// Spec: ADR 0068 §8 (the copies for encryption, compression and upload), §13 (The memory of Put) and §14, test 13.

import (
	"context"
	"runtime"
	"testing"

	"strata/internal/seal"
)

// testUploadChunk is the length of each chunk here, and the largest chunk of the filesystem.
const testUploadChunk = 256 * testKiB

// testUploadMemory is the live memory above that before Put, while all uploads that run hang in the store. The list
// has count blocks. Both numbers are the least of 3 samples.
func testUploadMemory(t *testing.T, count int) int64 {
	t.Helper()
	b := testNewBucket(t, testUploadChunk)
	blocks := b.blocks(seal.KindData, 0, count, testUploadChunk)
	gate := testNewGate(t, false)
	b.objects.on(testMethodPut, "", testRule{gate: gate})

	base := testLiveBytes()
	done := b.begin(context.Background(), blocks)
	b.until("32 uploads wait in the store", done, func() bool { return gate.entered.Load() >= testUploads })
	live := testLiveBytes() - base
	if running, _ := b.objects.atOnce(); running != testUploads {
		t.Errorf("%d uploads ran during the measurement, want 32 (ADR 0068 §13)", running)
	}

	gate.open()
	if _, err := b.ends(done); err != nil {
		t.Fatalf("Put = %v, want nil (ADR 0068 §13)", err)
	}
	b.wantObjects(blocks)
	runtime.KeepAlive(blocks) // the list is in the base, so it must be there in both measurements
	return live
}

// TestMemoryOfAnUpload covers ADR 0068 §13 and §14, test 13: each upload that runs has a copy of its plaintext and one
// body, and a block that waits has nothing. So the memory does not grow with the list.
func TestMemoryOfAnUpload(t *testing.T) {
	const (
		limit = testUploads*2*testUploadChunk + testMiB
		more  = 256 * testKiB
	)
	short := testUploadMemory(t, 64)
	long := testUploadMemory(t, 128)
	t.Logf("with 64 and 128 chunks of 256 KiB the live memory is %d and %d above that before Put, and the limit is %d", short, long, limit)
	if short > limit || long > limit {
		t.Errorf("with 64 and 128 chunks the live memory is %d and %d above that before Put, want at most %d (ADR 0068 §14, test 13)", short, long, limit)
	}
	if long > short+more {
		t.Errorf("with 128 chunks the live memory is %d, and %d with 64. Want at most %d more, since a block that waits has no copy (ADR 0068 §13)", long, short,
			more)
	}
}
