package volume

// Whether a filesystem can be created in a bucket, or an interrupted creation finished.
// decideCreation has the decision, and everything else here only asks what it wants to
// know, and words what it says.
//
// The state of a creation is in the bucket, and each run judges it anew. So there is no
// machine for it (ADR 0067 §10, exemption E19).
//
// Spec: docs/adr/0067-a-filesystem-has-a-level-that-only-rises-and-strata-create-writes-fsinfo-last.md §6, §12;
// docs/adr/0069-the-new-backend-answers-each-call-from-one-view-and-a-read-waits-while-the-store-is-away.md §20;
// docs/adr/0070-strata-only-mounts-and-strata-admin-describes-and-checks-a-filesystem.md §12, §13

import (
	"bytes"
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"

	"strata/internal/block"
	"strata/internal/inode"
	"strata/internal/seal"
	"strata/internal/store"
	"strata/internal/tree"
)

const (
	// maxStartBlocks is how many start blocks a bucket can have, and so how many blocks
	// one judgement fetches.
	maxStartBlocks = 16

	// maxListedKeys has room for strata-config, the start blocks, and one key more. Open
	// asks for as many when it looks for a foreign key.
	maxListedKeys = maxStartBlocks + 2
)

// CreateOptions is what a creation needs.
type CreateOptions struct {
	Objects            Objects
	Encrypted          bool
	Resume             bool
	MaxChunk           uint32 // bytes. 0 is the default of 1 MiB, or what strata-config says with Resume
	UID, GID           uint32
	AllowUnconditional bool
	Label              string           // any string. fsinfo.First cuts and cleans it
	Now                func() time.Time // nil for time.Now
}

// Creation is a bucket that JudgeCreation accepted. It never changes. Each Run is a run of
// its own, with a new writer, attempt and generation.
type Creation struct {
	options CreateOptions
	bucket  namedObjects
	config  []byte // with Resume, the strata-config that was judged; else nil
}

// JudgeCreation does step 2 of ADR 0067 §6, and writes nothing. nil Objects give
// ErrInvalid. If Encrypted is false, a key that is not nil gives ErrInvalid. If it is
// true, a nil key means that the key is not made yet. A creation that is resumed has its
// key, so with Resume a nil key gives seal.ErrNoKey. These come before the first request,
// in this order.
//
// TLA+: docs/tla/FsinfoSwap.tla PutConfig, Resume
func JudgeCreation(ctx context.Context, o CreateOptions, key *seal.Key) (*Creation, error) {
	switch {
	case o.Objects == nil:
		return nil, ErrInvalid
	case !o.Encrypted && key != nil:
		return nil, ErrInvalid
	case o.Encrypted && o.Resume && key == nil:
		return nil, seal.ErrNoKey
	}

	b := nameObjects(o.Objects)
	config, err := b.judgeConfig(ctx, o.Encrypted, key)
	if err != nil {
		return nil, err
	}
	reader := startBlockReader{bucket: b, sealer: config.sealer}
	defer reader.close()

	found := creationFindings{
		resume:            o.Resume,
		askedChunk:        o.MaxChunk,
		config:            config.state,
		configChunk:       config.maxChunk,
		configCompression: config.compression,
	}
	for {
		next := decideCreation(found)
		var err error
		switch next.step {
		case createAskRoot:
			found.root, err = answerOf(b.holds(ctx, formatTwoKey))
		case createAskFsinfo:
			found.fsinfo, err = answerOf(b.holds(ctx, seal.FsinfoObjectKey))
		case createAskListing:
			found.listed = true
			found.keys, err = b.listKeys(ctx, maxListedKeys)
		case createAskHiddenBlock:
			found.hiddenBlock, err = answerOf(b.holdsBlock(ctx))
		case createAskConfigAgain:
			found.configAgain, err = answerOf(b.holds(ctx, seal.ConfigObjectKey))
		case createAskBlock:
			var fetched blockFinding
			fetched, err = reader.judge(ctx, next.key)
			found.blocks = append(found.blocks, fetched)
		case createAccept:
			c := &Creation{options: o, bucket: b}
			if o.Resume {
				// The store may still hold the slice that it returned.
				c.config = bytes.Clone(config.object)
			}
			return c, nil
		default:
			return nil, b.errCreation(next, o, config)
		}
		if err != nil {
			return nil, err
		}
	}
}

// configState is what the first request showed of strata-config.
type configState uint8

const (
	configMissing configState = iota + 1
	configRefused
	configAgrees

	// The key is not made yet, so a sound strata-config is that of another creation.
	configKeyedNoKey
	configPlainNoKey
)

// judgedConfig is a strata-config with what was found out about it. sealer, maxChunk and
// compression are set only for configAgrees, and err only for configRefused.
type judgedConfig struct {
	state       configState
	object      []byte
	sealer      seal.Sealer
	maxChunk    uint32
	compression seal.Compression
	err         error
}

// judgeConfig reads strata-config and judges it with the key. An error means that the read
// failed. A strata-config that is refused is no error here, since what else the bucket
// holds can matter more.
func (b namedObjects) judgeConfig(ctx context.Context, encrypted bool, key *seal.Key) (judgedConfig, error) {
	object, err := b.readConfig(ctx)
	switch {
	case errors.Is(err, store.ErrNotFound):
		return judgedConfig{state: configMissing}, nil
	case errors.Is(err, seal.ErrConfigDamaged): // it is too long
		return judgedConfig{state: configRefused, err: err}, nil
	case err != nil:
		return judgedConfig{}, err
	}

	if encrypted && key == nil {
		c, err := seal.ReadUnverifiedConfig(object)
		switch {
		case err != nil:
			return judgedConfig{state: configRefused, err: b.errConfig(err)}, nil
		case c.Encrypted:
			return judgedConfig{state: configKeyedNoKey}, nil
		}
		return judgedConfig{state: configPlainNoKey}, nil
	}
	sealer, err := b.unlock(object, encrypted, key)
	if err != nil {
		return judgedConfig{state: configRefused, err: err}, nil
	}
	c := sealer.Config()
	return judgedConfig{
		state:       configAgrees,
		object:      object,
		sealer:      sealer,
		maxChunk:    c.MaxChunk,
		compression: c.Compression,
	}, nil
}

// answer is what one question about the bucket gave. The zero answer is that it was not
// asked yet.
type answer uint8

const (
	answerNo answer = iota + 1
	answerYes
)

// answerOf makes an answer of a result that is valid only without an error.
func answerOf(yes bool, err error) (answer, error) {
	switch {
	case err != nil:
		return 0, err
	case yes:
		return answerYes, nil
	}
	return answerNo, nil
}

// blockFinding is what a fetch showed of a block that can be a start block.
type blockFinding uint8

const (
	blockIsStart blockFinding = iota + 1
	blockIsOther
	blockIsGone
)

// creationFindings is all that decideCreation knows.
type creationFindings struct {
	resume            bool
	askedChunk        uint32 // 0 if the operator asked for none
	config            configState
	configChunk       uint32           // of a strata-config that agrees
	configCompression seal.Compression // the same

	root   answer // the root pointer of format 2 is there
	fsinfo answer
	listed bool
	keys   []string // the first maxListedKeys of the bucket

	hiddenBlock answer         // there is a block, asked for by the prefixes of blocks
	configAgain answer         // strata-config is there after all
	blocks      []blockFinding // of the listed blocks that can be start blocks, in their order
}

// creationStep is what JudgeCreation does next: ask for something, accept, or refuse.
type creationStep uint8

const (
	createAskRoot creationStep = iota + 1
	createAskFsinfo
	createAskListing
	createAskHiddenBlock
	createAskConfigAgain
	createAskBlock // fetch key

	createAccept

	createRefuseFormatTwo
	createRefuseConfig
	createRefuseNoConfig
	createRefuseOnlyForeign // key is the foreign object that firstForeign chose
	createRefuseForeign     // the same
	createRefuseAlone
	createRefuseStartBlocks
	createRefuseManyCreations
	createRefuseUsedBlock // key is the block
	createRefuseKeyedNoKey
	createRefusePlainNoKey
	createRefuseExists
	createRefuseFinished
	createRefuseNothing
	createRefuseChunk
	createRefuseCompression
	createRefuseContradiction // key is what only one of two requests found
)

// creationDecision is a step, with the key of the object that it is about, if any.
type creationDecision struct {
	step creationStep
	key  string
}

// decideCreation is the table of ADR 0067 §6. It is pure. Without an answer that it needs,
// it asks for it, so each request is made only if nothing before it decides.
func decideCreation(f creationFindings) creationDecision {
	switch {
	case f.root == 0:
		return creationDecision{step: createAskRoot}
	case f.root == answerYes:
		return creationDecision{step: createRefuseFormatTwo}
	case f.fsinfo == 0:
		return creationDecision{step: createAskFsinfo}
	case f.fsinfo == answerYes && f.config == configMissing:
		return decideDataWithoutConfig(f)
	case f.fsinfo == answerYes && f.resume:
		return creationDecision{step: createRefuseFinished}
	case f.fsinfo == answerYes:
		return creationDecision{step: createRefuseExists}
	case f.config == configRefused:
		return creationDecision{step: createRefuseConfig}
	case f.config == configKeyedNoKey:
		return creationDecision{step: createRefuseKeyedNoKey}
	case f.config == configPlainNoKey:
		return creationDecision{step: createRefusePlainNoKey}
	case !f.listed:
		return creationDecision{step: createAskListing}
	}

	// Every other text would say that such an object is missing.
	for _, key := range f.keys {
		if key == formatTwoKey || key == seal.FsinfoObjectKey ||
			key == seal.ConfigObjectKey && f.config == configMissing {
			return creationDecision{step: createRefuseContradiction, key: key}
		}
	}
	if f.config == configMissing {
		return decideWithoutConfig(f)
	}
	return decideWithConfig(f)
}

// decideWithoutConfig is decideCreation for a listing without any of the three objects
// that have a fixed key.
func decideWithoutConfig(f creationFindings) creationDecision {
	for _, key := range f.keys {
		if !isForeign(key) {
			return decideDataWithoutConfig(f)
		}
	}
	if len(f.keys) >= maxListedKeys {
		// Foreign keys can hide blocks that sort after them.
		switch f.hiddenBlock {
		case 0:
			return creationDecision{step: createAskHiddenBlock}
		case answerYes:
			return decideDataWithoutConfig(f)
		}
	}
	key, found := firstForeign(f.keys)
	switch {
	case found:
		return creationDecision{step: createRefuseOnlyForeign, key: key}
	case f.resume:
		return creationDecision{step: createRefuseNothing}
	}
	return creationDecision{step: createAccept}
}

// decideDataWithoutConfig is decideCreation for a bucket with data of strata, in which the
// first request found no strata-config. A creation that runs at the same time can have
// stored it since, and the operator must not be told to restore it then.
func decideDataWithoutConfig(f creationFindings) creationDecision {
	switch f.configAgain {
	case 0:
		return creationDecision{step: createAskConfigAgain}
	case answerYes:
		return creationDecision{step: createRefuseContradiction, key: seal.ConfigObjectKey}
	}
	return creationDecision{step: createRefuseNoConfig}
}

// decideWithConfig is decideCreation for a strata-config that agrees. The keys are taken
// in their order, and the first that makes strata refuse is the one that is named. Only if
// that is a foreign key, firstForeign chooses the name from the whole listing.
func decideWithConfig(f creationFindings) creationDecision {
	configListed := false
	starts := 0
	for _, key := range f.keys {
		if key == seal.ConfigObjectKey {
			configListed = true
			continue
		}
		if isForeign(key) {
			named, _ := firstForeign(f.keys)
			return creationDecision{step: createRefuseForeign, key: named}
		}
		if _, ok := startBlockRef(key); !ok {
			return creationDecision{step: createRefuseUsedBlock, key: key}
		}
		if starts == maxStartBlocks {
			return creationDecision{step: createRefuseManyCreations}
		}
		if starts == len(f.blocks) {
			return creationDecision{step: createAskBlock, key: key}
		}
		switch f.blocks[starts] {
		case blockIsStart:
			starts++
		case blockIsGone:
			return creationDecision{step: createRefuseContradiction, key: key}
		default:
			return creationDecision{step: createRefuseUsedBlock, key: key}
		}
	}
	switch {
	case !configListed:
		// This comes before the acceptance: a creation that is resumed does not write
		// strata-config, so it would make a filesystem without one.
		return creationDecision{step: createRefuseContradiction, key: seal.ConfigObjectKey}
	case !f.resume && starts == 0:
		return creationDecision{step: createRefuseAlone}
	case !f.resume:
		return creationDecision{step: createRefuseStartBlocks}
	case f.askedChunk != 0 && f.askedChunk != f.configChunk:
		return creationDecision{step: createRefuseChunk}
	case f.configCompression == seal.CompressionDeflate:
		// Another release began it. Open takes such a filesystem, but this one makes none.
		return creationDecision{step: createRefuseCompression}
	}
	return creationDecision{step: createAccept}
}

// startBlockRef returns the Ref of the start block that key can be the key of, and false
// for a key that no start block has. 32 zero bytes name no block.
func startBlockRef(key string) (block.Ref, bool) {
	digits, ok := strings.CutPrefix(key, seal.KindInodeFile.Prefix())
	if !ok || len(digits) != hex.EncodedLen(len(seal.Name{})) {
		return block.Ref{}, false
	}
	ref := block.Ref{Kind: seal.KindInodeFile}
	if _, err := hex.Decode(ref.Name[:], []byte(digits)); err != nil || ref.Name == (seal.Name{}) {
		return block.Ref{}, false
	}
	// Decode takes upper case too, and Key writes lower case.
	return ref, ref.Key() == key
}

// listKeys returns the first limit keys of the bucket.
func (b namedObjects) listKeys(ctx context.Context, limit int) ([]string, error) {
	objects, err := b.list(ctx, "", limit)
	if err != nil {
		return nil, err
	}
	keys := make([]string, len(objects))
	for i, o := range objects {
		keys[i] = o.Key
	}
	return keys, nil
}

// startBlockReader fetches the blocks that can be start blocks. It makes its layer for the
// first of them, since most buckets have none.
type startBlockReader struct {
	bucket namedObjects
	sealer seal.Sealer
	layer  *block.Layer
	codec  inode.Codec
}

// open makes the layer and the codec, once.
func (r *startBlockReader) open() error {
	if r.layer != nil {
		return nil
	}
	layout, err := tree.DataLayout(r.sealer.Config().MaxChunk)
	if err != nil {
		return fmt.Errorf("%s: %w", r.bucket.name, err)
	}
	if r.codec, err = inode.NewCodec(layout); err != nil {
		return fmt.Errorf("%s: %w", r.bucket.name, err)
	}
	// ReadOnly, so that a judgement cannot store a block.
	r.layer, err = block.New(block.Options{Objects: block.ReadOnly(r.bucket.objects), Sealer: r.sealer})
	if err != nil {
		return fmt.Errorf("%s: %w", r.bucket.name, err)
	}
	return nil
}

// close waits for the end of every request. A fetch does not end with the context of its
// caller at once, so without this one could outlive the judgement.
func (r *startBlockReader) close() {
	if r.layer != nil {
		r.layer.Close()
	}
}

// judge fetches the block key, which startBlockRef accepts. An error means that the fetch
// says nothing about the block.
func (r *startBlockReader) judge(ctx context.Context, key string) (blockFinding, error) {
	if err := r.open(); err != nil {
		return 0, err
	}
	ref, _ := startBlockRef(key)
	plaintext, err := r.layer.Fetch(ctx, ref)
	if ctxErr := ctx.Err(); ctxErr != nil {
		return 0, r.bucket.errUnread(key, ctxErr)
	}
	switch {
	case err == nil && isStartBlock(r.codec, plaintext):
		return blockIsStart, nil
	case err == nil, errors.Is(err, block.ErrDamaged), errors.Is(err, seal.ErrNewer):
		return blockIsOther, nil
	case errors.Is(err, block.ErrMissing):
		return blockIsGone, nil
	}
	// The text of a *block.Error names the key once more.
	var failed *block.Error
	if errors.As(err, &failed) {
		err = failed.Err
	}
	return 0, r.bucket.errUnread(key, err)
}

// errCreation is the error for a decision that refuses. None but that for a strata-config
// that is refused has a cause.
func (b namedObjects) errCreation(d creationDecision, o CreateOptions, config judgedConfig) error {
	held := "a strata-config of a filesystem that is not encrypted"
	if o.Encrypted {
		held = "a strata-config that was made with this key"
	}
	switch d.step {
	case createRefuseFormatTwo:
		return b.errFormatTwo()
	case createRefuseConfig:
		return config.err
	case createRefuseNoConfig:
		return b.errNoConfig()
	case createRefuseOnlyForeign:
		return b.errOnlyForeign(d.key)
	case createRefuseForeign:
		return b.errForeign(d.key)
	case createRefuseAlone:
		return fmt.Errorf(`%s holds %s, and no other object; if a creation was interrupted here, finish it with `+
			`"strata admin create --resume", or delete strata-config with a tool of the store and start again; `+
			`if none was, strata-config was copied from another filesystem`, b.name, held)
	case createRefuseStartBlocks:
		return fmt.Errorf(`%s holds %s, and blocks of an interrupted creation, but no fsinfo; if a creation was `+
			`interrupted here, finish it with "strata admin create --resume"; if none was, these objects were copied `+
			`from another filesystem`, b.name, held)
	case createRefuseManyCreations:
		return fmt.Errorf("%s holds the blocks of more than %d interrupted creations; use another bucket", b.name, maxStartBlocks)
	case createRefuseUsedBlock:
		return fmt.Errorf("%s holds strata-config and the block %s, which no interrupted creation leaves, but no fsinfo; "+
			"it may be a filesystem that lost its fsinfo, so strata admin create does not write to it", b.name, quoteKey(d.key))
	case createRefuseKeyedNoKey:
		return fmt.Errorf(`%s already holds a strata-config, so no key file was made; if a creation was interrupted here, `+
			`finish it with "strata admin create --resume" and its key file, without --generate-key; `+
			`if none was, strata-config was copied from another filesystem`, b.name)
	case createRefusePlainNoKey:
		return fmt.Errorf("%s already holds the strata-config of a filesystem that is not encrypted, so no key file was made", b.name)
	case createRefuseExists:
		return fmt.Errorf("%s already holds a strata filesystem, so nothing was created; mount it to use it", b.name)
	case createRefuseFinished:
		return fmt.Errorf("%s holds strata-config and fsinfo, so its creation finished; mount it", b.name)
	case createRefuseNothing:
		return fmt.Errorf("%s holds nothing, so there is no creation to resume; leave out --resume to make a filesystem", b.name)
	case createRefuseChunk:
		return fmt.Errorf("%s: strata-config has a chunk size of %d KiB, and --chunk-size asks for %d KiB; "+
			"leave out --chunk-size to finish this creation", b.name, config.maxChunk/1024, o.MaxChunk/1024)
	case createRefuseCompression:
		return fmt.Errorf("%s: strata-config has compression deflate, and this release of strata does not compress; "+
			"finish this creation with the release that began it", b.name)
	case createRefuseContradiction:
		return fmt.Errorf("%s: one request found %s, and another did not; if something else is writing to the bucket, "+
			"run the command again when it has ended; if not, look at that object", b.name, quoteKey(d.key))
	}
	// decideCreation returns no other step. If it did, the bucket must not be accepted.
	return fmt.Errorf("%s: strata cannot say what the bucket holds", b.name)
}
