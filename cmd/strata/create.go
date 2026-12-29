package main

// strata create makes a filesystem of bucket format 3. Nothing can mount one yet, so no
// command line reaches it: only tests call runCreate.
//
// The run is a straight line, and its state is in the bucket. So there is no machine for it
// (ADR 0067 §10, exemption E19). The checks of its flags judge whether an input is fit to
// use, and not who may act, so they are no policy (exemption E8).
//
// Spec: docs/adr/0067-a-filesystem-has-a-level-that-only-rises-and-strata-create-writes-fsinfo-last.md §6, §10, §12;
// docs/adr/0062-client-side-encryption-derives-every-key-from-one-key-file-and-a-configuration-object-says-how-to-open-the-bucket.md §8, §9, §10;
// docs/adr/0073-a-block-is-compressed-before-it-is-encrypted-and-each-body-says-how-it-is-stored.md §6

import (
	"context"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"strata/internal/fsm"
	"strata/internal/seal"
	"strata/internal/store"
	"strata/internal/volume"
)

// createEnv is what strata create takes from its surroundings. A test replaces fields.
type createEnv struct {
	// open opens the bucket and creates nothing. For a local directory that does not
	// exist, the error matches fs.ErrNotExist.
	open  func(ref bucketRef, source bucketFlags) (store.Store, error)
	now   func() time.Time
	write func(f *os.File, b []byte) (int, error) // writes the key file
	sync  func(f *os.File) error                  // syncs the key file, and then its directory
}

// processCreateEnv is the env of a real run.
func processCreateEnv() createEnv {
	return createEnv{
		open:  openExisting,
		now:   time.Now,
		write: (*os.File).Write,
		sync:  (*os.File).Sync,
	}
}

// runCreate runs strata create with args, which leave out the word create, and returns
// the exit status. SIGINT and SIGTERM end the context that it makes from ctx.
//
// Spec: docs/adr/0067-a-filesystem-has-a-level-that-only-rises-and-strata-create-writes-fsinfo-last.md §6, §12
func runCreate(ctx context.Context, args []string, stdout, stderr io.Writer, env createEnv) int {
	flags := flag.NewFlagSet(commandName("create"), flag.ContinueOnError)
	given := registerCreateFlags(flags)
	if err := parseFlags(flags, args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			err = writeCreateHelp(stdout, flags)
		}
		return endCreate(stderr, err)
	}
	flags.Visit(func(f *flag.Flag) {
		if f.Name == "chunk-size" {
			given.chunkGiven = true
		}
	})

	ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stop()
	// Without this, Go ends the program at a write to a broken pipe on descriptor 1 or 2,
	// which could be between the key file and the bucket. With it, the write only fails.
	// Nobody reads the channel, and the signal is dropped once it is full.
	brokenPipe := make(chan os.Signal, 1)
	signal.Notify(brokenPipe, syscall.SIGPIPE)
	defer signal.Stop(brokenPipe)

	log := slog.New(slog.NewTextHandler(stderr, &slog.HandlerOptions{Level: slog.LevelInfo}))
	restoreStdLog := routeStdLog(log)
	defer restoreStdLog()
	logBuild(log, currentBuild())

	return endCreate(stderr, createFilesystem(ctx, given, stdout, stderr, log, env))
}

// endCreate prints err, if there is one, and returns the exit status.
func endCreate(stderr io.Writer, err error) int {
	if err == nil {
		return 0
	}
	fmt.Fprintln(stderr, "strata: "+escapeText(err.Error()))
	var usage usageError
	if errors.As(err, &usage) {
		fmt.Fprintf(stderr, "Run \"%s --help\" to list the flags.\n", commandName("create"))
		return 2
	}
	return 1
}

// createFlags holds the values of the flags of strata create.
type createFlags struct {
	source             bucketFlags
	keyFile            *string
	generateKey        *bool
	noEncryption       *bool
	chunkKiB           *int
	chunkGiven         bool // --chunk-size was given, also with its default
	compression        *string
	uid, gid           *int
	resume             *bool
	allowUnconditional *bool
}

// registerCreateFlags defines the flags of strata create in fs.
func registerCreateFlags(fs *flag.FlagSet) createFlags {
	// parseFlags reports help by its error, so the value itself is not needed.
	fs.Bool("help", false, "print this help, then exit")
	// The default of --compression depends on another flag, so only its usage says it.
	return createFlags{
		source:             registerBucketFlags(fs),
		keyFile:            fs.String("key-file", "", "encrypt the filesystem with the key in the file at `PATH`, which holds exactly 32 random bytes"),
		generateKey:        fs.Bool("generate-key", false, "make the key file first; there must be nothing at its path"),
		noEncryption:       fs.Bool("no-encryption", false, "make a filesystem that is not encrypted"),
		chunkKiB:           fs.Int("chunk-size", 1024, "chunk size in `KiB`, at most 16384 for a plain filesystem and 32768 for an encrypted one; 0 means the default"),
		compression:        fs.String("compression", "", "`METHOD` to compress the data with: none or deflate. The default is deflate for a plain filesystem and none for an encrypted one, for which the text above says what deflate gives away"),
		uid:                fs.Int("uid", -1, "owner `UID` of the root directory (-1: the user strata runs as)"),
		gid:                fs.Int("gid", -1, "owner `GID` of the root directory (-1: the group strata runs as)"),
		resume:             fs.Bool("resume", false, "finish a creation that was interrupted"),
		allowUnconditional: fs.Bool("allow-unconditional-root", false, "if the store answers a conditional write with HTTP 501, write strata-config and fsinfo without a condition; nothing else may then write to the bucket. A write that got no reply can still land later, and can replace a later strata-config or fsinfo. A saved copy of strata-config repairs the first"),
	}
}

// createPlan is a command line of strata create that was accepted.
type createPlan struct {
	source   bucketFlags
	ref      bucketRef
	keyFile  string // empty for a plain filesystem
	generate bool
	options  volume.CreateOptions // without the Objects
}

// The largest --chunk-size in KiB. That of a plain filesystem is the largest that a
// strata-config can hold.
const (
	maxPlainChunkKiB     = 16384
	maxEncryptedChunkKiB = 32768
)

// judgeCreateFlags judges the command line, and opens no bucket. The first fault in the
// order of ADR 0067 §6 is the one reported. The refusals of ADR 0076 §3 come between its
// cases 2 and 3.
func judgeCreateFlags(given createFlags) (createPlan, error) {
	bucket, keyFile := *given.source.bucket, *given.keyFile
	if bucket == "" {
		return createPlan{}, errBucketRequired
	}
	ref, err := parseBucketSpec(bucket)
	if err != nil {
		return createPlan{}, usageError{err}
	}
	if err := judgeStoreFlags(ref, given.source); err != nil {
		return createPlan{}, err
	}

	// parseFlags refuses an empty value, so an empty one was not given.
	encrypted := keyFile != ""
	switch {
	case !encrypted && !*given.noEncryption:
		return createPlan{}, usageErrorf("give --key-file PATH to make an encrypted filesystem, or --no-encryption to make one that is not encrypted")
	case encrypted && *given.noEncryption:
		return createPlan{}, usageErrorf("--key-file and --no-encryption cannot be given together")
	case *given.generateKey && !encrypted:
		return createPlan{}, usageErrorf("--generate-key needs --key-file, which says where to make the key file")
	case *given.generateKey && *given.resume:
		return createPlan{}, usageErrorf("--generate-key cannot be given with --resume: a creation that is resumed has its key file already")
	}

	compression, err := compressionFlag(*given.compression)
	if err != nil {
		return createPlan{}, usageError{err}
	}
	maxChunk, err := createChunkSize(*given.chunkKiB, encrypted)
	if err != nil {
		return createPlan{}, usageError{err}
	}
	if !given.chunkGiven {
		// So that --resume compares only what the operator asked for.
		maxChunk = 0
	}
	uid, gid := currentIDs()
	if uid, err = ownerID("--uid", *given.uid, uid); err != nil {
		return createPlan{}, usageError{err}
	}
	if gid, err = ownerID("--gid", *given.gid, gid); err != nil {
		return createPlan{}, usageError{err}
	}

	if encrypted && os.IsPathSeparator(keyFile[len(keyFile)-1]) {
		return createPlan{}, usageErrorf("--key-file %s names a directory; give the path of a file", strconv.QuoteToASCII(keyFile))
	}
	if ref.localDir != "" {
		if leadsToTwoDirectories(ref.localDir) {
			return createPlan{}, usageErrorf(`--bucket %s has a ".." that can lead to two different directories; give the path of the directory without ".."`, strconv.QuoteToASCII(bucket))
		}
		if encrypted {
			inside, err := keyFileInBucket(ref.localDir, keyFile, *given.generateKey)
			if err != nil {
				return createPlan{}, fmt.Errorf("strata cannot tell whether --key-file %s is inside the directory of the bucket, so nothing was created: %w", strconv.QuoteToASCII(keyFile), err)
			}
			if inside {
				return createPlan{}, usageErrorf("--key-file %s is inside the directory of the bucket, so whoever can read the bucket would have the key; choose another place", strconv.QuoteToASCII(keyFile))
			}
		}
	}

	return createPlan{
		source:   given.source,
		ref:      ref,
		keyFile:  keyFile,
		generate: *given.generateKey,
		options: volume.CreateOptions{
			Encrypted:          encrypted,
			Resume:             *given.resume,
			MaxChunk:           maxChunk,
			Compression:        compression,
			UID:                uid,
			GID:                gid,
			AllowUnconditional: *given.allowUnconditional,
			Label:              createLabel(),
		},
	}, nil
}

// compressionFlag reads --compression, which is empty if it was not given. 0 then lets
// internal/volume take the default, or what strata-config says (ADR 0073 §6).
func compressionFlag(word string) (seal.Compression, error) {
	switch word {
	case "":
		return 0, nil
	case "none":
		return seal.CompressionNone, nil
	case "deflate":
		return seal.CompressionDeflate, nil
	}
	return 0, fmt.Errorf("--compression %s is not known; give none or deflate", strconv.QuoteToASCII(word))
}

// createChunkSize is chunkSizeBytes with the ranges of format 3.
func createChunkSize(kib int, encrypted bool) (uint32, error) {
	kind, largest := "a plain", maxPlainChunkKiB
	if encrypted {
		kind, largest = "an encrypted", maxEncryptedChunkKiB
	}
	if kib < 0 || kib > largest {
		return 0, fmt.Errorf("--chunk-size %d is out of range: for %s filesystem it cannot be negative or more than %d KiB", kib, kind, largest)
	}
	return chunkSizeBytes(kib)
}

// createLabel says who made the filesystem. fsinfo.First cuts and cleans it.
func createLabel() string {
	host, _ := os.Hostname()
	return host + "/" + strconv.Itoa(os.Getpid())
}

// leadsToTwoDirectories says whether dir, the directory of a local bucket, has a ".." that
// the system and filepath.Clean can take to different places. The store shortens its paths
// as text, so the bucket that is judged would not be the one that is written.
//
// An error of the system says false, since the open of the bucket then reports it.
func leadsToTwoDirectories(dir string) bool {
	elements := strings.FieldsFunc(dir, func(r rune) bool {
		return r < 0x80 && os.IsPathSeparator(uint8(r))
	})
	if !slices.Contains(elements, "..") {
		return false
	}
	short := filepath.Clean(dir)
	for {
		found, err := os.Stat(dir)
		shortFound, shortErr := os.Stat(short)
		missing, shortMissing := errors.Is(err, fs.ErrNotExist), errors.Is(shortErr, fs.ErrNotExist)
		switch {
		case err != nil && !missing:
			return false
		case missing != shortMissing, shortErr != nil && !shortMissing:
			return true
		case !missing:
			return !os.SameFile(found, shortFound)
		}

		// Neither exists, so what is above them decides.
		above, shortAbove := directoryAbove(dir), directoryAbove(short)
		if above == dir && shortAbove == short {
			// Only if the working directory itself is gone.
			return false
		}
		dir, short = above, shortAbove
	}
}

// directoryAbove returns path without its last element, and "." or "/" at the end.
func directoryAbove(path string) string {
	return trimSeparators(parentDir(trimSeparators(path)))
}

// trimSeparators drops the separators at the end of path, but keeps a lone one.
func trimSeparators(path string) string {
	for len(path) > 1 && os.IsPathSeparator(path[len(path)-1]) {
		path = path[:len(path)-1]
	}
	return path
}

// keyFileInBucket says whether the key file is inside bucketDir, the directory of a local
// bucket. Without generate, it judges the file that a link at keyFile leads to as well. No
// path is shortened as text, since that could name another directory (ADR 0067 §6).
func keyFileInBucket(bucketDir, keyFile string, generate bool) (bool, error) {
	bucket, err := os.Stat(bucketDir)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}

	parent := parentDir(keyFile)
	found, err := os.Stat(parent)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	inside, err := isAtOrBelow(parent, found, bucket)
	if inside || err != nil || generate {
		return inside, err
	}

	if _, err := os.Stat(keyFile); err != nil {
		// The read of the key file reports it.
		return false, nil
	}
	target, err := filepath.EvalSymlinks(keyFile)
	if err != nil {
		return false, err
	}
	parent = parentDir(target)
	if found, err = os.Stat(parent); err != nil {
		return false, err
	}
	return isAtOrBelow(parent, found, bucket)
}

// isAtOrBelow says whether the directory at path, which info is about, is dir or below it.
// It goes up with "..", as the system takes it, until a directory is its own parent.
func isAtOrBelow(path string, info, dir fs.FileInfo) (bool, error) {
	for {
		if os.SameFile(info, dir) {
			return true, nil
		}
		if !os.IsPathSeparator(path[len(path)-1]) {
			path += string(os.PathSeparator)
		}
		path += ".."
		above, err := os.Stat(path)
		if err != nil {
			return false, err
		}
		if os.SameFile(above, info) {
			return false, nil
		}
		info = above
	}
}

// createFilesystem is strata create after its flags were read.
//
// Spec: docs/adr/0067-a-filesystem-has-a-level-that-only-rises-and-strata-create-writes-fsinfo-last.md §6
func createFilesystem(ctx context.Context, given createFlags, stdout, stderr io.Writer, log *slog.Logger, env createEnv) error {
	p, err := judgeCreateFlags(given)
	if err != nil {
		return err
	}
	p.options.Now = env.now

	// The key is destroyed when this returns, and so before the result is printed.
	name, config, err := p.create(ctx, stderr, log, env)
	if err != nil {
		return err
	}
	if _, err := io.WriteString(stdout, p.result(config)); err != nil {
		err = fmt.Errorf("%s: the filesystem was created, but the result could not be printed; mount it, and keep a copy of strata-config, and of the key file if the filesystem is encrypted: %w", name, err)
		if p.generate {
			err = fmt.Errorf("%w; %s", err, p.keyFileStays())
		}
		return err
	}
	return nil
}

// create does steps 1 to 8 of ADR 0067 §6, but for the check of the flags. It returns the
// name of the store and what the new filesystem is.
func (p createPlan) create(ctx context.Context, stderr io.Writer, log *slog.Logger, env createEnv) (name string, config seal.Config, err error) {
	var key *seal.Key
	defer func() {
		if key != nil {
			destroyKey(log, key)
		}
	}()
	if p.keyFile != "" && !p.generate {
		if key, err = readKeyFile(p.keyFile, uint32(os.Geteuid()), judgeNewKey); err != nil {
			return "", seal.Config{}, p.adviseGenerateKey(err)
		}
	}

	// creation stays nil for a directory that does not exist, which finish makes.
	var creation *volume.Creation
	bucket, err := env.open(p.ref, p.source)
	switch {
	case err == nil:
		name = bucket.Name()
		if creation, err = p.judge(ctx, bucket, key); err != nil {
			return "", seal.Config{}, err
		}
	case p.ref.localDir == "" || !errors.Is(err, fs.ErrNotExist):
		return "", seal.Config{}, fmt.Errorf("bucket: %w", err)
	default:
		name = "local:" + p.ref.localDir
		if p.options.Resume {
			return "", seal.Config{}, fmt.Errorf("%s holds nothing, so there is no creation to resume; leave out --resume to make a filesystem", name)
		}
	}

	if p.options.Encrypted && p.options.Compression == seal.CompressionDeflate {
		if _, err := io.WriteString(stderr, compressionWarning); err != nil {
			return "", seal.Config{}, fmt.Errorf("the warning about compression could not be printed, so nothing was created: %w", err)
		}
	}
	if err := ctx.Err(); err != nil {
		return "", seal.Config{}, fmt.Errorf("%s: the creation was interrupted, and nothing was written; run the command again: %w", name, err)
	}

	if p.generate {
		if key, err = makeKeyFile(p.keyFile, env); err != nil {
			return "", seal.Config{}, err
		}
	}
	config, err = p.finish(ctx, creation, name, key, env)
	if err != nil {
		if p.generate {
			err = p.adviseKeyFile(err)
		}
		return "", seal.Config{}, err
	}
	return name, config, nil
}

// judge asks internal/volume whether the filesystem can be created in bucket.
func (p createPlan) judge(ctx context.Context, bucket store.Store, key *seal.Key) (*volume.Creation, error) {
	o := p.options
	o.Objects = bucket
	return volume.JudgeCreation(ctx, o, key)
}

// finish does steps 5 to 8 of ADR 0067 §6. If creation is nil, the bucket is a local
// directory that does not exist, and it makes it. The directory stays, whatever follows.
func (p createPlan) finish(ctx context.Context, creation *volume.Creation, name string, key *seal.Key, env createEnv) (seal.Config, error) {
	if creation == nil {
		if err := os.MkdirAll(p.ref.localDir, 0o755); err != nil {
			return seal.Config{}, fmt.Errorf("%s: the directory could not be made: %w", name, err)
		}
		bucket, err := env.open(p.ref, p.source)
		if err != nil {
			return seal.Config{}, fmt.Errorf("bucket: %w", err)
		}
		// An interrupt does not end this judgement. Run looks at the context before its
		// first write, and says that nothing was stored.
		if creation, err = p.judge(context.WithoutCancel(ctx), bucket, key); err != nil {
			return seal.Config{}, err
		}
	}
	return creation.Run(ctx, key)
}

// destroyKey clears the key. No caller destroys it twice, so a second time is a fault of
// the program, which must not stay silent (ADR 0062 §10, ADR 0014 §9).
func destroyKey(log *slog.Logger, key *seal.Key) {
	if err := key.Destroy(); errors.Is(err, fsm.ErrIllegal) {
		log.Error("key: illegal transition", "machine", "key", "from", "Spent", "event", "Destroy", "err", err)
	}
}

// adviseGenerateKey adds to err, with which the read of the key file failed, how to make
// one. It does so only if nothing is at the path and a file can be made there: a link that
// leads nowhere, or a missing directory, can be a secret store that is not mounted.
func (p createPlan) adviseGenerateKey(err error) error {
	if p.options.Resume || !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if _, lookErr := os.Lstat(p.keyFile); !errors.Is(lookErr, fs.ErrNotExist) {
		return err
	}
	if _, lookErr := os.Stat(parentDir(p.keyFile)); lookErr != nil {
		return err
	}
	return fmt.Errorf("%w; to make a new key file, give --generate-key", err)
}

// keyFileStays is what every error says after this run made its key file.
func (p createPlan) keyFileStays() string {
	return "the key file " + strconv.QuoteToASCII(p.keyFile) + " stays; keep it, since it can be the key of a filesystem in this bucket"
}

// adviseKeyFile adds to err what to do with the key file that this run made. After
// volume.ErrConfigTaken no advice fits, since the strata-config that is there is of
// another key.
func (p createPlan) adviseKeyFile(err error) error {
	advice := p.keyFileStays()
	switch {
	case errors.Is(err, volume.ErrConfigStored):
		advice += "; to finish a creation here, use it with --resume and without --generate-key"
	case errors.Is(err, volume.ErrConfigTaken):
	default:
		advice += "; for another try, use it without --generate-key"
	}
	return fmt.Errorf("%w; %s", err, advice)
}

// result is what strata create prints of the filesystem that it made.
func (p createPlan) result(config seal.Config) string {
	encryption := "none"
	if config.Encrypted {
		encryption = "aes-256-gcm"
	}
	var b strings.Builder
	fmt.Fprintf(&b, "created bucket=%s format=3 id=%s\n",
		strconv.QuoteToASCII(*p.source.bucket), hex.EncodeToString(config.ID[:]))
	fmt.Fprintf(&b, "encryption=%s max-chunk=%d compression=%s root-uid=%d root-gid=%d\n",
		encryption, config.MaxChunk, config.Compression, p.options.UID, p.options.GID)
	if config.Encrypted {
		fmt.Fprintf(&b, "key-file=%s\n", strconv.QuoteToASCII(p.keyFile))
		b.WriteString("Keep a copy of the key file and of strata-config. Without both, nobody can read the data.\n")
	} else {
		b.WriteString("Keep a copy of strata-config. Without it, strata does not open the filesystem.\n")
	}
	return b.String()
}

// compressionWarning is printed before an encrypted filesystem with compression is made,
// and is in the help (ADR 0073 §6).
const compressionWarning = `Without compression, someone who can read the bucket but has no key can already see roughly how large your files are. With compression, that person also sees how well each part of a file shrinks. This can show what kind of data it holds and where it changes, and makes known files easier to recognise.

If a file holds a secret near text that comes from outsiders, as logs, mailboxes and databases often do, it can help them to guess the secret. They need no access to this filesystem to do that.

If this matters, do not use compression. This cannot be changed later.
`

// createHelpText is the help of strata create up to the warning about compression.
const createHelpText = `strata create - make a filesystem in an empty bucket

It writes to the bucket, and refuses one that already holds something.

Usage:
  strata create --bucket BUCKET --key-file PATH [--generate-key] [flags]
  strata create --bucket BUCKET --no-encryption [flags]
  strata create --bucket BUCKET --resume --key-file PATH [flags]
  strata create --bucket BUCKET --resume --no-encryption [flags]

The key file holds the key of an encrypted filesystem. If you lose it, you lose
the data: nothing in the bucket helps, and nobody can help. Keep a copy of the
key file, and a copy of the object strata-config.

If a creation was interrupted, --resume finishes it. Give the same --key-file or
--no-encryption, and the same --uid and --gid.

Do not run two creations in one local directory at once.

Exit status:
  0  the filesystem was created
  1  the bucket was refused, or the creation failed
  2  the command line is wrong

With --key-file and --compression deflate:

`

// writeCreateHelp writes what strata create --help prints, flags being the flags it lists.
func writeCreateHelp(w io.Writer, flags *flag.FlagSet) error {
	if _, err := io.WriteString(w, createHelpText+compressionWarning+"\n"+flagsIntro); err != nil {
		return err
	}
	return writeFlags(w, flags)
}
