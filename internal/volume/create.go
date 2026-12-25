package volume

// How a filesystem is created in a bucket that JudgeCreation accepted: strata-config first,
// then the first block, and fsinfo last. So a bucket with fsinfo has all the rest.
//
// The run is a straight line, and its state is in the bucket. So there is no machine for it
// (ADR 0067 §10, exemption E19).
//
// Spec: docs/adr/0067-a-filesystem-has-a-level-that-only-rises-and-strata-create-writes-fsinfo-last.md §6, §8, §10, §12;
// docs/adr/0073-a-block-is-compressed-before-it-is-encrypted-and-each-body-says-how-it-is-stored.md §6, §14

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"time"

	"strata/internal/block"
	"strata/internal/fsinfo"
	"strata/internal/inode"
	"strata/internal/seal"
	"strata/internal/store"
	"strata/internal/tree"
	"strata/internal/vfs"
)

// defaultMaxChunk is the max-chunk of a new filesystem if the operator asks for none.
const defaultMaxChunk = 1 << 20

// defaultCompression is the compression of a new filesystem if the operator does not say.
// In an encrypted one the lengths of compressed blocks tell something about the files, so
// there the operator has to ask for it (ADR 0073 §6).
func defaultCompression(encrypted bool) seal.Compression {
	if encrypted {
		return seal.CompressionNone
	}
	return seal.CompressionDeflate
}

// Run does steps 6 to 8. It judges key as JudgeCreation does, but if Encrypted is
// true, a nil key always gives seal.ErrNoKey. With Resume it unlocks the strata-config
// that JudgeCreation read, with this key. Beside an error the Config is zero.
func (c *Creation) Run(ctx context.Context, key *seal.Key) (seal.Config, error) {
	switch {
	case !c.options.Encrypted && key != nil:
		return seal.Config{}, ErrInvalid
	case c.options.Encrypted && key == nil:
		return seal.Config{}, seal.ErrNoKey
	}

	object := c.config
	if !c.options.Resume {
		var err error
		if object, err = c.makeConfig(key); err != nil {
			return seal.Config{}, err
		}
	}
	// This comes before the write, so that no strata-config is stored that this key does
	// not open.
	sealer, err := c.bucket.unlock(object, c.options.Encrypted, key)
	if err != nil {
		return seal.Config{}, err
	}

	if !c.options.Resume {
		if err := c.storeConfig(ctx, object); err != nil {
			return seal.Config{}, err
		}
	}
	now := time.Now
	if c.options.Now != nil {
		now = c.options.Now
	}
	at := now().UnixNano()
	active, err := c.storeFirstBlock(ctx, sealer, at)
	if err != nil {
		return seal.Config{}, c.bucket.errBlockNotStored(err)
	}
	if err := c.storeFsinfo(ctx, sealer, active, at); err != nil {
		return seal.Config{}, err
	}
	return sealer.Config(), nil
}

// makeConfig makes the strata-config of a new filesystem, with an id of its own.
func (c *Creation) makeConfig(key *seal.Key) ([]byte, error) {
	maxChunk := c.options.MaxChunk
	if maxChunk == 0 {
		maxChunk = defaultMaxChunk
	}
	compression := c.options.Compression
	if compression == 0 {
		compression = defaultCompression(c.options.Encrypted)
	}
	var object []byte
	var err error
	if c.options.Encrypted {
		object, err = seal.NewKeyedConfig(maxChunk, compression, key)
	} else {
		object, err = seal.NewPlainConfig(maxChunk, compression)
	}
	if err != nil {
		return nil, fmt.Errorf("%s: %w", c.bucket.name, err)
	}
	return object, nil
}

// storeConfig is step 6: it writes strata-config on the condition that there is none. One
// read decides, whatever the reply was.
//
// TLA+: docs/tla/FsinfoSwap.tla PutConfig
func (c *Creation) storeConfig(ctx context.Context, object []byte) error {
	b := c.bucket
	// A write under a context that has ended would only bring a doubt.
	if err := ctx.Err(); err != nil {
		return b.errConfigNotStored(err)
	}
	_, writeErr := b.objects.PutIfMatch(ctx, seal.ConfigObjectKey, object, "")
	verdict, readErr := b.settleConfig(ctx, object)
	switch {
	case verdict == fsinfo.Ours:
		return nil
	case verdict == fsinfo.Theirs:
		return b.errConfigTaken(" and wrote nothing")
	case verdict != fsinfo.Unchanged:
		return b.errConfigInDoubt(writeErr, readErr)
	case !errors.Is(writeErr, store.ErrUnsupported):
		return b.errConfigNotStored(writeErr)
	case !c.options.AllowUnconditional:
		return b.errConfigUnsupported()
	}
	return b.putConfig(ctx, object, writeErr)
}

// putConfig writes the same strata-config once more, without a condition. The operator
// allowed that, the store has just refused a condition with refusal, and a read has found
// no object. A second read decides.
//
// FsinfoSwap.tla leaves out a store without conditional writes, so this is no action of
// it.
func (b namedObjects) putConfig(ctx context.Context, object []byte, refusal error) error {
	if err := ctx.Err(); err != nil {
		return b.errConfigNotStored(refusal, err)
	}
	writeErr := b.objects.Put(ctx, seal.ConfigObjectKey, object)
	verdict, readErr := b.settleConfig(ctx, object)
	switch {
	case verdict == fsinfo.Ours:
		return nil
	case verdict == fsinfo.Theirs && writeErr == nil:
		return b.errConfigTaken("")
	}
	// Without a reply, the write can still land, also over what the read has shown.
	return b.errConfigLate(refusal, writeErr, readErr)
}

// settleConfig reads strata-config once, and compares it with object, which this run
// wrote. It has the verdicts of a creation's fsinfo: Ours, Theirs, and Unchanged if there
// is no object. The error is not nil only if the read decided nothing, and the verdict is
// then 0.
func (b namedObjects) settleConfig(ctx context.Context, object []byte) (fsinfo.Verdict, error) {
	got, err := b.readConfig(ctx)
	switch {
	case errors.Is(err, store.ErrNotFound):
		return fsinfo.Unchanged, nil
	case errors.Is(err, seal.ErrConfigDamaged): // it is too long
		return fsinfo.Theirs, nil
	case err != nil:
		return 0, err
	case bytes.Equal(got, object):
		return fsinfo.Ours, nil
	}
	return fsinfo.Theirs, nil
}

// storeFirstBlock is step 7: it stores the block that holds the root directory, and
// returns the record of the inode file. at is the time of the directory. The error has no
// name of the store.
func (c *Creation) storeFirstBlock(ctx context.Context, sealer seal.Sealer, at int64) (inode.FileRecord, error) {
	layout, err := tree.DataLayout(sealer.Config().MaxChunk)
	if err != nil {
		return inode.FileRecord{}, err
	}
	codec, err := inode.NewCodec(layout)
	if err != nil {
		return inode.FileRecord{}, err
	}
	layer, err := block.New(block.Options{Objects: c.bucket.objects, Sealer: sealer})
	if err != nil {
		return inode.FileRecord{}, err
	}
	defer layer.Close()

	ref, plaintext, active, err := firstBlock(layer, codec, inode.Record{
		// A new one in each run, so that no two runs share a block.
		Generation: inode.NewGeneration(),
		Type:       vfs.TypeDir,
		Mode:       0o755,
		UID:        c.options.UID,
		GID:        c.options.GID,
		ATime:      at,
		MTime:      at,
		CTime:      at,
		BTime:      at,
		Change:     1,
		NLink:      2,
		Parent:     inode.Root,
	})
	if err != nil {
		return inode.FileRecord{}, err
	}
	if err := layer.Store(ctx, ref, plaintext); err != nil {
		return inode.FileRecord{}, err
	}
	return active, nil
}

// storeFsinfo is step 8: it writes fsinfo on the condition that there is none. Without an
// ETag in the reply, one read decides.
//
// TLA+: docs/tla/FsinfoSwap.tla CreateOK, CreateReplyLost, CreateRefused, CreateLate
func (c *Creation) storeFsinfo(ctx context.Context, sealer seal.Sealer, active inode.FileRecord, at int64) error {
	b := c.bucket
	attempt, err := fsinfo.First(fsinfo.Point{
		Time:    at,
		Change:  1,
		Writer:  fsinfo.NewID(),
		Attempt: fsinfo.NewID(),
		Label:   c.options.Label,
		Active:  active,
	})
	if err != nil {
		return b.errFsinfoNotStored(err)
	}
	payload, err := attempt.Encode()
	if err != nil {
		return b.errFsinfoNotStored(err)
	}
	object, err := sealer.SealFsinfo(payload)
	if err != nil {
		return b.errFsinfoNotStored(err)
	}

	if err := ctx.Err(); err != nil {
		return b.errFsinfoNotStored(err)
	}
	etag, writeErr := b.objects.PutIfMatch(ctx, seal.FsinfoObjectKey, object, "")
	if writeErr == nil && etag != "" {
		return nil
	}
	verdict, readErr := b.settleFsinfo(ctx, sealer, attempt)
	switch {
	case verdict == fsinfo.Ours:
		return nil
	case verdict == fsinfo.Theirs:
		return b.errCreated()
	case verdict != fsinfo.Unchanged:
		return b.errFsinfoInDoubt(writeErr, readErr)
	case !errors.Is(writeErr, store.ErrUnsupported):
		return b.errFsinfoNotStored(writeErr)
	case !c.options.AllowUnconditional:
		return b.errFsinfoUnsupported()
	}
	return b.putFsinfo(ctx, sealer, attempt, object, writeErr)
}

// putFsinfo is putConfig for fsinfo. object is that of attempt.
//
// FsinfoSwap.tla leaves out a store without conditional writes, so this is no action of
// it.
func (b namedObjects) putFsinfo(ctx context.Context, sealer seal.Sealer, attempt *fsinfo.Info, object []byte, refusal error) error {
	if err := ctx.Err(); err != nil {
		return b.errFsinfoNotStored(refusal, err)
	}
	writeErr := b.objects.Put(ctx, seal.FsinfoObjectKey, object)
	verdict, readErr := b.settleFsinfo(ctx, sealer, attempt)
	switch {
	case verdict == fsinfo.Ours:
		return nil
	case verdict == fsinfo.Theirs && writeErr == nil:
		return b.errCreated()
	}
	return b.errFsinfoLate(refusal, writeErr, readErr)
}

// settleFsinfo reads fsinfo once, and judges it for a creation that sent attempt: Ours,
// Theirs, or Unchanged if there is no object. The error is not nil only if the read
// decided nothing, and the verdict is then 0.
//
// TLA+: docs/tla/FsinfoSwap.tla CreateProbeOurs, CreateProbeUnchanged, CreateProbeTheirs, CreateProbeFailed
func (b namedObjects) settleFsinfo(ctx context.Context, sealer seal.Sealer, attempt *fsinfo.Info) (fsinfo.Verdict, error) {
	got, _, err := b.readFsinfo(ctx, sealer, false)
	var level *fsinfo.LevelError
	switch {
	case errors.As(err, &level):
		return fsinfo.Theirs, nil
	case errors.Is(err, store.ErrNotFound):
		got = nil
	case err != nil:
		return 0, err
	}
	return fsinfo.Judge(got, nil, attempt, attempt.Writer), nil
}

// stopError is the error of a creation that stopped. It matches errors whose words are
// not in its text.
type stopError struct {
	text    string
	matches []error
}

func (e *stopError) Error() string   { return e.text }
func (e *stopError) Unwrap() []error { return e.matches }

// errStop returns an error that matches each of kinds, and each cause that is not nil.
// Only the causes add their text, in their order.
func (b namedObjects) errStop(text string, kinds []error, causes ...error) error {
	e := &stopError{text: b.name + ": " + text, matches: kinds}
	for _, cause := range causes {
		if cause != nil {
			e.text += ": " + cause.Error()
			e.matches = append(e.matches, cause)
		}
	}
	return e
}

// errConfigTaken is for a strata-config that is not of this run. wrote is " and wrote
// nothing", or empty after an unconditional write.
func (b namedObjects) errConfigTaken(wrote string) error {
	return b.errStop("another run of strata create has written strata-config, so this run stopped"+wrote+
		`; if no other run is active, finish that creation with "strata create --resume", `+
		"and for an encrypted filesystem with the key file of that run",
		[]error{ErrConfigTaken})
}

func (b namedObjects) errConfigNotStored(causes ...error) error {
	return b.errStop("strata-config was not stored; run the command again",
		[]error{ErrNotStored}, causes...)
}

func (b namedObjects) errConfigInDoubt(causes ...error) error {
	return b.errStop(`it is not known whether strata-config was stored; run "strata create --resume", `+
		"and if that finds nothing, run this command again",
		[]error{ErrInDoubt, ErrConfigStored}, causes...)
}

// errConfigLate does not match ErrConfigStored: --resume can find nothing, and would then
// advise to make a new filesystem in this bucket.
func (b namedObjects) errConfigLate(causes ...error) error {
	return b.errStop("it is not known whether strata-config was stored, and that write can still replace a later strata-config; "+
		"make the filesystem in another, empty bucket",
		[]error{ErrInDoubt}, causes...)
}

func (b namedObjects) errConfigUnsupported() error {
	return b.errStop("the store does not support conditional writes, so nothing was written; "+
		`see "strata --check" and --allow-unconditional-root`,
		[]error{ErrNotStored, store.ErrUnsupported})
}

func (b namedObjects) errBlockNotStored(cause error) error {
	return b.errStop(`the first block was not stored; run "strata create --resume" to finish the creation`,
		[]error{ErrNotStored, ErrConfigStored}, cause)
}

// errCreated is for an fsinfo of another writer. That need not be another creation: after
// a lost reply, a mount can have stored a point before the read.
func (b namedObjects) errCreated() error {
	return b.errStop("the filesystem was created, by this run or by another; mount it, "+
		"and keep a copy of strata-config, and of the key file if the filesystem is encrypted",
		[]error{ErrConfigStored})
}

func (b namedObjects) errFsinfoNotStored(causes ...error) error {
	return b.errStop(`fsinfo was not stored; run "strata create --resume" to finish the creation`,
		[]error{ErrNotStored, ErrConfigStored}, causes...)
}

func (b namedObjects) errFsinfoInDoubt(causes ...error) error {
	return b.errStop(`it is not known whether fsinfo was stored; run "strata create --resume", `+
		"which finishes the creation or says to mount the filesystem",
		[]error{ErrInDoubt, ErrConfigStored}, causes...)
}

// errFsinfoLate does not match ErrConfigStored: --resume can finish the creation, and the
// late write can then replace the fsinfo of a filesystem that is in use.
func (b namedObjects) errFsinfoLate(causes ...error) error {
	return b.errStop("it is not known whether fsinfo was stored, and that write can still replace a later fsinfo; "+
		"make the filesystem in another, empty bucket",
		[]error{ErrInDoubt}, causes...)
}

func (b namedObjects) errFsinfoUnsupported() error {
	return b.errStop("the store does not support conditional writes, so fsinfo was not stored; "+
		`to finish the creation, run "strata create --resume --allow-unconditional-root"`,
		[]error{ErrNotStored, ErrConfigStored, store.ErrUnsupported})
}
