package bucketfs

// How the bytes of a file change. One step writes all bytes of a call or none.
//
// Spec: docs/adr/0069-the-new-backend-answers-each-call-from-one-view-and-a-read-waits-while-the-store-is-away.md §6, §7

import (
	"context"

	"strata/internal/point"
	"strata/internal/policy"
	"strata/internal/vfs"
)

const (
	// chunkExtra is the bookkeeping of a changed chunk, which counts if chunks are small.
	chunkExtra = 1 << 10

	// writeExtra is for the blocks of the trees and of the inode file that a cold write reads.
	writeExtra = 512 << 10
)

// Write writes data at off, and says how many bytes that were and how safe they are.
func (f *FS) Write(ctx context.Context, c vfs.Caller, h vfs.Handle, off uint64, data []byte, how vfs.Stability) (uint32, vfs.Stability, error) {
	if err := f.mayChange(ctx); err != nil {
		return 0, vfs.Unstable, err
	}
	if len(data) == 0 {
		return 0, vfs.FileSync, nil
	}
	// This is no policy, by exemption E31 (docs/adr/exemptions.md): it is one comparison with
	// one rule, which judges the range and not the caller.
	limit := f.MaxFileSize()
	if off >= limit {
		return 0, vfs.Unstable, vfs.ErrFBig
	}
	data = data[:min(uint64(len(data)), limit-off)]
	at, err := decodeHandle(h)
	if err != nil {
		return 0, vfs.Unstable, err
	}

	// A caller who may not write is told so before the call waits for room.
	isUnstable := how == vfs.Unstable
	err = f.look(ctx, at.number, isUnstable, func(ctx context.Context, r *reader) error {
		o, err := r.resolve(ctx, at, f.points.Sets().ViewObject(at.number))
		if err != nil {
			return err
		}
		return judgeWrite(c, &o)
	})
	if err != nil {
		return 0, vfs.Unstable, err
	}

	call := point.Call{
		Room:       writeRoom(off, len(data), f.sealer.Config().MaxChunk),
		Bulk:       isUnstable,
		Waits:      !isUnstable,
		Repeatable: !isUnstable,
	}
	err = f.apply(ctx, at.number, call, func(s *stepRun) error {
		o, err := s.resolve(at)
		if err != nil {
			return err
		}
		// The file can have changed since the look, so this answer is the one that counts (ADR
		// 0032).
		if err := judgeWrite(c, &o); err != nil {
			return err
		}
		if err := s.Write(o.number, off, data); err != nil {
			return err
		}
		o.record.MTime, o.record.CTime = s.now, s.now
		o.record.ClearVerifier()
		return s.save(&o)
	})
	if err != nil {
		return 0, vfs.Unstable, err
	}
	if isUnstable {
		return uint32(len(data)), vfs.Unstable, nil
	}
	return uint32(len(data)), vfs.FileSync, nil
}

// judgeWrite asks the policy whether c may write o. The look and the step share it, so that
// they cannot ask different questions.
func judgeWrite(c vfs.Caller, o *object) error {
	return policy.Unix().Check(policy.Request{Op: policy.OpWrite, Caller: c, Object: o.policyObject()})
}

// writeRoom is a good guess of the room that a write of length bytes at off needs: the full
// length of each chunk that it touches, and what comes with them. length is at least 1, and
// the range ends at the largest file size or before it. A guess that is too small costs only
// another request (ADR 0068 §13).
func writeRoom(off uint64, length int, chunk uint32) int64 {
	first := off / uint64(chunk)
	last := (off + uint64(length) - 1) / uint64(chunk)
	return int64(last-first+1)*(int64(chunk)+chunkExtra) + writeExtra
}
