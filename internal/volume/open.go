package volume

// How a filesystem is opened: which objects are read, in which order, and what each
// refusal says.
//
// Spec: docs/adr/0067-a-filesystem-has-a-level-that-only-rises-and-strata-create-writes-fsinfo-last.md §1, §3, §7, §12;
// docs/adr/0069-the-new-backend-answers-each-call-from-one-view-and-a-read-waits-while-the-store-is-away.md §20;
// docs/adr/0070-strata-only-mounts-and-strata-admin-describes-and-checks-a-filesystem.md §3, §12

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"strata/internal/fsinfo"
	"strata/internal/fsm"
	"strata/internal/inode"
	"strata/internal/seal"
	"strata/internal/store"
)

// formatTwoKey is the key of the root pointer of format 2. No filesystem of format 3 has
// such an object.
const formatTwoKey = "root"

// formatTwoPrefixes are what every other key of format 2 begins with.
var formatTwoPrefixes = [...]string{"chunks/", "snapshots/"}

// Open does steps 2 to 8 of ADR 0067 §7. The mode comes from Encrypted, and never from a
// nil key (ADR 0062 §10). If Encrypted is true, it calls seal.UnlockKeyed, and a nil Key
// gives seal.ErrNoKey. If it is false, it calls seal.UnlockPlain, and a Key that is not
// nil gives ErrInvalid. Both errors come before the first request. So does ErrInvalid for
// nil Objects or a nil Log, which is judged before the key.
//
// For a level above fsinfo.KnownLevel, it returns a *fsinfo.LevelError unless ReadOnly is
// true. With ReadOnly it logs fsinfo.LevelWarning once at Warn. An active root whose
// record is newer gives an *inode.VersionError in both modes, unless the level was refused
// first.
//
// For an fsinfo with a reservation, it returns a *fsinfo.ReservedError unless ReadOnly is
// true. With ReadOnly it logs fsinfo.ReservedWarning once at Warn. An Open that fails logs
// nothing.
//
// TLA+: docs/tla/FsinfoSwap.tla Load
func Open(ctx context.Context, o Options) (*Volume, error) {
	switch {
	case o.Objects == nil || o.Log == nil:
		return nil, ErrInvalid
	case o.Encrypted && o.Key == nil:
		return nil, seal.ErrNoKey
	case !o.Encrypted && o.Key != nil:
		return nil, ErrInvalid
	}

	b := nameObjects(o.Objects)
	object, err := b.readConfig(ctx)
	if errors.Is(err, store.ErrNotFound) {
		return nil, b.explainNoConfig(ctx)
	}
	if err != nil {
		return nil, err
	}
	sealer, err := b.unlock(object, o.Encrypted, o.Key)
	if err != nil {
		return nil, err
	}

	// This comes before fsinfo, so that a bucket which holds both formats is not taken
	// for one of format 3.
	old, err := b.holds(ctx, formatTwoKey)
	if err != nil {
		return nil, err
	}
	if old {
		return nil, b.errFormatTwo()
	}

	v := &Volume{
		bucket:             b,
		sealer:             sealer,
		log:                o.Log,
		now:                o.Now,
		readOnly:           o.ReadOnly,
		allowUnconditional: o.AllowUnconditional,
		writer:             fsinfo.NewID(),
		label:              o.Label,
		fsinfoKnowledge:    fsm.NewMachine(fsinfoStates, fsinfoKnown),
	}
	if v.now == nil {
		v.now = time.Now
	}
	at := v.clock()
	info, etag, err := b.readFsinfo(ctx, sealer, o.ReadOnly)
	if errors.Is(err, store.ErrNotFound) {
		return nil, b.explainNoFsinfo(ctx)
	}
	if err != nil {
		return nil, err
	}
	// readFsinfo must not refuse this: a mount that runs has to learn from the same read
	// that there is another writer, and would else stay in doubt.
	if !o.ReadOnly && info.Reservation.ID != (fsinfo.ID{}) {
		return nil, fmt.Errorf("%s: %w", b.name,
			&fsinfo.ReservedError{Label: info.Label, Since: info.Reservation.Since, Time: info.Time})
	}
	v.turn.Lock()
	defer v.turn.Unlock()
	v.accept(info, etag, at)
	return v, nil
}

// fixedError is an error with a pinned text that cannot hold the text of its cause. It
// still matches the cause.
type fixedError struct {
	text  string
	cause error
}

func (e *fixedError) Error() string { return e.text }
func (e *fixedError) Unwrap() error { return e.cause }

// namedObjects is a bucket with the name that every text about it begins with.
type namedObjects struct {
	objects Objects
	name    string
}

// nameObjects uses the name of the store that the operator gave, and not that of the
// wrapper, which only adds " (read-only)" to it.
func nameObjects(o Objects) namedObjects {
	if r, ok := o.(store.ReadOnly); ok {
		return namedObjects{objects: o, name: r.Store.Name()}
	}
	return namedObjects{objects: o, name: o.Name()}
}

// errUnread is the error for a read of key that failed.
func (b namedObjects) errUnread(key string, err error) error {
	return fmt.Errorf("%s: %s cannot be read: %w%s", b.name, key, err, forbiddenHint(err))
}

// forbiddenHint is the ending of a text about err. It is empty unless the store denied
// access. strata cannot tell a wrong key from a missing permission, so the text says "may".
//
// Spec: ADR 0069 §20
func forbiddenHint(err error) string {
	if !errors.Is(err, store.ErrForbidden) {
		return ""
	}
	return "; the keys may be wrong or lack a permission: strata needs s3:GetObject and s3:ListBucket, and s3:PutObject to write"
}

// readConfig reads strata-config, and judges only its length. The error matches
// store.ErrNotFound only if there is no such object.
func (b namedObjects) readConfig(ctx context.Context) ([]byte, error) {
	object, err := b.objects.Get(store.WithMaxBytes(ctx, seal.MaxConfigObject), seal.ConfigObjectKey)
	if err == nil {
		return object, nil
	}
	if isTooLarge(err) {
		return nil, b.errConfigDamaged(seal.ErrConfigDamaged)
	}
	return nil, b.errUnread(seal.ConfigObjectKey, err)
}

// unlock judges strata-config and the key.
func (b namedObjects) unlock(object []byte, encrypted bool, key *seal.Key) (seal.Sealer, error) {
	var sealer seal.Sealer
	var err error
	if encrypted {
		sealer, err = seal.UnlockKeyed(object, key)
	} else {
		sealer, err = seal.UnlockPlain(object)
	}
	if err != nil {
		return nil, b.errConfig(err)
	}
	return sealer, nil
}

// errConfig is the error for a strata-config, or a key, that seal refused with err.
func (b namedObjects) errConfig(err error) error {
	var format *seal.UnknownFormatError
	switch {
	case errors.Is(err, seal.ErrConfigDamaged):
		return b.errConfigDamaged(err)
	case errors.As(err, &format):
		return fmt.Errorf("%s: %s: %w", b.name, seal.ConfigObjectKey, err)
	}
	return fmt.Errorf("%s: %w", b.name, err)
}

func (b namedObjects) errConfigDamaged(cause error) error {
	return &fixedError{text: b.name + ": strata-config is damaged; restore it from your copy", cause: cause}
}

func (b namedObjects) errFormatTwo() error {
	return fmt.Errorf("%s holds a strata filesystem of bucket format 2, and this release reads format 3; "+
		`make a new filesystem in another, empty bucket with "strata admin create", and copy the files into it as the README says`, b.name)
}

// errNoConfig is the refusal of a bucket with data of strata and without strata-config. It
// has no cause: JudgeCreation returns it too, and a refused creation has lost nothing.
func (b namedObjects) errNoConfig() error {
	return fmt.Errorf("%s holds strata data but no strata-config; restore strata-config from your copy", b.name)
}

// errLostRoot is the refusal of a bucket that holds key, a key of format 2, and no root
// pointer. It has no cause.
//
// Spec: ADR 0069 §20
func (b namedObjects) errLostRoot(key string) error {
	return fmt.Errorf("%s holds %s, a key that strata used in bucket format 2, but no root; "+
		"do not empty this bucket: it can be a filesystem that lost its object root; "+
		"restore root from a backup or an older version", b.name, quoteKey(key))
}

// errOnlyForeign is the refusal of a bucket that holds no object of format 3, and the
// foreign object key, which firstForeign chose.
func (b namedObjects) errOnlyForeign(key string) error {
	if isFormatTwo(key) {
		return b.errLostRoot(key)
	}
	return fmt.Errorf("%s holds no strata filesystem, but it holds %s, which strata did not write", b.name, quoteKey(key))
}

// errForeign is the refusal of a bucket that holds strata-config, no fsinfo, and the
// foreign object key, which firstForeign chose.
func (b namedObjects) errForeign(key string) error {
	if isFormatTwo(key) {
		return b.errLostRoot(key)
	}
	return fmt.Errorf("%s holds strata-config but no fsinfo, and it holds %s, which strata did not write", b.name, quoteKey(key))
}

// readFsinfo reads fsinfo once, and judges it as steps 5 to 8 of ADR 0067 §7. The ETag is
// that of the bytes that were judged. Every error has the text of §7, and three kinds of
// it can be told apart:
//
//   - one that matches store.ErrNotFound: there is no such object;
//   - one that holds a *fsinfo.LevelError: the level is above fsinfo.KnownLevel, and
//     readOnly is false. Nothing after the level was looked at;
//   - every other one: the read decided nothing.
//
// With readOnly, an Info can have a level above fsinfo.KnownLevel. In both modes it can
// have a reservation, which only Open refuses.
func (b namedObjects) readFsinfo(ctx context.Context, s seal.Sealer, readOnly bool) (*fsinfo.Info, string, error) {
	object, etag, err := b.objects.GetWithETag(store.WithMaxBytes(ctx, seal.MaxFsinfoObject), seal.FsinfoObjectKey)
	switch {
	case isTooLarge(err):
		return nil, "", fmt.Errorf("%s: fsinfo is too long: %w", b.name, seal.ErrCorrupt)
	case err != nil:
		return nil, "", b.errUnread(seal.FsinfoObjectKey, err)
	case etag == "":
		return nil, "", fmt.Errorf("%s returned no ETag for fsinfo, so strata cannot tell one version of it from another", b.name)
	}

	payload, err := s.OpenFsinfo(object)
	if err != nil {
		var format *seal.UnknownFormatError
		if errors.As(err, &format) {
			return nil, "", fmt.Errorf("%s: %s: %w", b.name, seal.FsinfoObjectKey, err)
		}
		return nil, "", fmt.Errorf("%s: %w", b.name, err)
	}

	// The level is judged before the rest, so that a filesystem which is only newer is
	// never called damaged.
	level, err := fsinfo.PayloadLevel(payload)
	if err != nil {
		return nil, "", fmt.Errorf("%s: %w", b.name, err)
	}
	if level > fsinfo.KnownLevel && !readOnly {
		return nil, "", fmt.Errorf("%s: %w", b.name, &fsinfo.LevelError{Level: level})
	}
	info, err := fsinfo.Decode(payload)
	if err != nil {
		return nil, "", fmt.Errorf("%s: %w", b.name, err)
	}
	if info.ActiveVersion != 0 {
		// Decode accepts this at a higher level, but no path leads to a file without
		// the active root.
		return nil, "", fmt.Errorf("%s: %w", b.name, &inode.VersionError{File: true, Version: info.ActiveVersion})
	}
	return info, etag, nil
}

// isTooLarge reports whether a read ended at its limit.
func isTooLarge(err error) bool {
	var tooLarge *store.TooLargeError
	return errors.As(err, &tooLarge)
}

// explainNoConfig finds out what a bucket without strata-config holds, and returns the
// refusal. It stops at the first request that decides.
func (b namedObjects) explainNoConfig(ctx context.Context) error {
	old, err := b.holds(ctx, formatTwoKey)
	if err != nil {
		return err
	}
	if old {
		return b.errFormatTwo()
	}
	hasFsinfo, err := b.holds(ctx, seal.FsinfoObjectKey)
	if err != nil {
		return err
	}
	if hasFsinfo {
		return &fixedError{text: b.errNoConfig().Error(), cause: ErrLost}
	}
	key, found, err := b.firstUnderBlocks(ctx)
	if err != nil {
		return err
	}
	if found && isBlockKey(key) {
		return &fixedError{text: b.errNoConfig().Error(), cause: ErrLost}
	}
	if found {
		// Another program can have an object such as b/photo.jpg.
		return b.errNoConfig()
	}
	key, found, err = b.foreignKey(ctx)
	if err != nil {
		return err
	}
	if found {
		return b.errOnlyForeign(key)
	}
	return fmt.Errorf(`%s holds no filesystem; make one with "strata admin create"`, b.name)
}

// explainNoFsinfo is explainNoConfig for a bucket that holds a sound strata-config, no
// root pointer of format 2 and no fsinfo.
func (b namedObjects) explainNoFsinfo(ctx context.Context) error {
	key, found, err := b.firstUnderBlocks(ctx)
	if err != nil {
		return err
	}
	if found {
		refusal := fmt.Errorf(`%s holds strata-config and blocks but no fsinfo; if its creation was interrupted, `+
			`"strata admin create --resume" finishes it; if not, fsinfo was lost`, b.name)
		// An interrupted creation leaves a block of metadata, and never a chunk.
		if isBlockKey(key) && strings.HasPrefix(key, seal.KindData.Prefix()) {
			return &fixedError{text: refusal.Error(), cause: ErrLost}
		}
		return refusal
	}
	key, found, err = b.foreignKey(ctx)
	if err != nil {
		return err
	}
	if found {
		return b.errForeign(key)
	}
	return fmt.Errorf(`%s holds strata-config and nothing else; if its creation was interrupted, `+
		`"strata admin create --resume" finishes it; if not, strata-config was copied from another filesystem`, b.name)
}

// holds reports whether there is an object with this key.
func (b namedObjects) holds(ctx context.Context, key string) (bool, error) {
	_, err := b.objects.Head(ctx, key)
	switch {
	case err == nil:
		return true, nil
	case errors.Is(err, store.ErrNotFound):
		return false, nil
	}
	return false, b.errUnread(key, err)
}

// blockPrefixes are what the key of every block begins with, in the order in which they
// are listed.
var blockPrefixes = [...]string{seal.KindData.Prefix(), seal.KindIndirect.Prefix()}

// holdsBlock reports whether there is an object where blocks are.
func (b namedObjects) holdsBlock(ctx context.Context) (bool, error) {
	_, found, err := b.firstUnderBlocks(ctx)
	return found, err
}

// firstUnderBlocks returns the key of the first object where blocks are. It need not be
// the key of a block.
func (b namedObjects) firstUnderBlocks(ctx context.Context) (key string, found bool, err error) {
	for _, prefix := range blockPrefixes {
		objects, err := b.list(ctx, prefix, 1)
		if err != nil {
			return "", false, err
		}
		if len(objects) > 0 {
			return objects[0].Key, true, nil
		}
	}
	return "", false, nil
}

// isBlockKey reports whether key has the form of the key of a block: a prefix, and then a
// name as block.Ref.Key writes it.
func isBlockKey(key string) bool {
	for _, prefix := range blockPrefixes {
		digits, ok := strings.CutPrefix(key, prefix)
		if ok {
			return len(digits) == hex.EncodedLen(len(seal.Name{})) &&
				strings.Trim(digits, "0123456789abcdef") == ""
		}
	}
	return false
}

// foreignKey returns the foreign key that a refusal names, of the first maxListedKeys of
// the bucket. One key would do to find any, but others can sort before a key of format 2.
func (b namedObjects) foreignKey(ctx context.Context) (key string, found bool, err error) {
	keys, err := b.listKeys(ctx, maxListedKeys)
	if err != nil {
		return "", false, err
	}
	key, found = firstForeign(keys)
	return key, found, nil
}

// firstForeign chooses the foreign key that a refusal names: the first key of format 2, or
// else the first foreign key. A file such as .DS_Store sorts before chunks/, and must not
// hide a filesystem that lost its root pointer.
//
// Spec: ADR 0069 §20
func firstForeign(keys []string) (key string, found bool) {
	for _, k := range keys {
		if isFormatTwo(k) {
			return k, true
		}
		if !found && isForeign(k) {
			key, found = k, true
		}
	}
	return key, found
}

// isFormatTwo reports whether key is one of format 2 other than its root pointer.
func isFormatTwo(key string) bool {
	for _, prefix := range formatTwoPrefixes {
		if strings.HasPrefix(key, prefix) {
			return true
		}
	}
	return false
}

// isForeign reports whether strata has no object of this key, in format 3 or as the root
// pointer of format 2. The other keys of format 2 are foreign too. An object of format 3 is
// not foreign even where none is expected: another creation can store one between two
// requests, and it must not be said that strata did not write it.
func isForeign(key string) bool {
	switch key {
	case seal.ConfigObjectKey, seal.FsinfoObjectKey, formatTwoKey:
		return false
	}
	for _, prefix := range blockPrefixes {
		if strings.HasPrefix(key, prefix) {
			return false
		}
	}
	return true
}

// list returns the first limit objects under prefix. store.ErrNotFound is an error here
// and never an empty result: a store gives it for a bucket that does not exist.
func (b namedObjects) list(ctx context.Context, prefix string, limit int) ([]store.ObjectInfo, error) {
	objects, err := b.objects.List(ctx, prefix, "", limit)
	switch {
	case err == nil:
		return objects, nil
	case errors.Is(err, store.ErrNotFound):
		return nil, &fixedError{
			text:  b.name + `: the store answers "not found" to a listing; make sure that the bucket exists, and that its name and --endpoint are right`,
			cause: err,
		}
	}
	return nil, fmt.Errorf("%s: the objects cannot be listed: %w%s", b.name, err, forbiddenHint(err))
}

// maxQuotedKey is how many bytes of a key a text shows. S3 permits no longer key, so only
// a hostile server or a local directory has one, and it could flood the log.
const maxQuotedKey = 1024

// quoteKey is how a text shows the key of an object, which somebody else chose. The dots
// after a key that was cut are outside the quotes, so they are not taken for a part of it.
func quoteKey(key string) string {
	if len(key) > maxQuotedKey {
		return strconv.QuoteToASCII(key[:maxQuotedKey]) + "..."
	}
	return strconv.QuoteToASCII(key)
}
