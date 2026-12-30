package main

// The mount of a filesystem of bucket format 3: its flags, how it starts and serves, and how
// it stops. run calls it.
//
// Spec: docs/adr/0069-the-new-backend-answers-each-call-from-one-view-and-a-read-waits-while-the-store-is-away.md §16, §17, §18, §19, §20, §25

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"

	"strata/internal/bucketfs"
	"strata/internal/nfs"
	"strata/internal/policy"
	"strata/internal/seal"
	"strata/internal/sunrpc"
	"strata/internal/volume"
)

// mountFlags holds the values of the flags of the mount.
type mountFlags struct {
	source             bucketFlags
	listen             *string
	export             *string
	allowRoot          *bool
	readOnly           *bool
	verbose            *bool
	version            *bool
	allowUnconditional *bool
	interval           *time.Duration
	cacheMiB           *int
	maxDirtyMiB        *int
	keyFile            *string
	asyncNamespace     *bool
}

// keyFileUsage describes the --key-file of the mount, of info and of check (ADR 0070 §1).
const keyFileUsage = "the key of an encrypted filesystem: the file at `PATH`, which holds exactly 32 random bytes"

// registerMountFlags defines the flags of the mount in fs.
//
// Spec: docs/adr/0069-the-new-backend-answers-each-call-from-one-view-and-a-read-waits-while-the-store-is-away.md §17
func registerMountFlags(fs *flag.FlagSet) mountFlags {
	// parseFlags reports help by its error, so the value itself is not needed.
	fs.Bool("help", false, "print this help, then exit")
	return mountFlags{
		source:             registerBucketFlags(fs),
		listen:             fs.String("listen", "127.0.0.1:20490", "`ADDRESS` to serve NFS on"),
		export:             fs.String("export", "/", "exported `PATH` clients mount"),
		allowRoot:          fs.Bool("allow-root", false, "honour a client's claim to be uid or gid 0 instead of treating it as nobody (65534); anyone who can reach the port can then act as root in this filesystem. Unrelated to --allow-unconditional-root"),
		readOnly:           fs.Bool("read-only", false, "refuse all modifications"),
		verbose:            fs.Bool("verbose", false, "verbose logging"),
		version:            fs.Bool("version", false, "print the version, commit and Go toolchain of this build, then exit"),
		allowUnconditional: fs.Bool("allow-unconditional-root", false, "if the store answers a conditional write with HTTP 501, write fsinfo without a condition; nothing else may then write to the bucket, and a second mount goes undetected. A write that got no reply can still land later, and can put an older state back"),
		interval:           fs.Duration("commit-interval", 5*time.Second, "how often to store changes that no call waits for, as a `DURATION` such as 5s"),
		cacheMiB:           fs.Int("cache", 256, "size of the block cache in `MiB`; 0 means no cache"),
		maxDirtyMiB:        fs.Int("max-dirty", 256, "the most unsaved changes to hold, in `MiB`, before a call waits for the store; at least 10, and more for chunks above 1 MiB"),
		keyFile:            fs.String("key-file", "", keyFileUsage),
		asyncNamespace:     fs.Bool("async-namespace", false, "answer a call that creates, removes or renames a name, or changes attributes, before the change is in the bucket; a crash can then undo it"),
	}
}

// mountPlan is a command line of the mount that was accepted.
type mountPlan struct {
	source             bucketFlags
	ref                bucketRef
	listen             string
	export             string
	allowRoot          bool
	readOnly           bool
	allowUnconditional bool
	interval           time.Duration
	cacheMiB           int
	maxDirtyMiB        int
	keyFile            string // empty without --key-file
	asyncNamespace     bool
}

// judgeMountFlags judges the command line, and opens and contacts nothing. The first fault
// in the order of ADR 0069 §17 is the one reported. A refusal is a usageError, but not if
// strata cannot find out whether the key file is in the bucket.
//
// The checks judge whether an input is fit to run with, and not who may act, so they are no
// policy (exemption E8).
//
// Spec: docs/adr/0069-the-new-backend-answers-each-call-from-one-view-and-a-read-waits-while-the-store-is-away.md §17
func judgeMountFlags(given mountFlags) (mountPlan, error) {
	bucket, keyFile := *given.source.bucket, *given.keyFile
	if bucket == "" {
		return mountPlan{}, errBucketRequired
	}
	ref, err := parseBucketSpec(bucket)
	if err != nil {
		return mountPlan{}, usageError{err: err}
	}
	if err := judgeStoreFlags(ref, given.source); err != nil {
		return mountPlan{}, err
	}
	if *given.cacheMiB < 0 {
		return mountPlan{}, usageErrorf("--cache %d is negative: give a size in MiB, or 0 for no cache", *given.cacheMiB)
	}
	if *given.maxDirtyMiB <= 0 {
		return mountPlan{}, usageErrorf("--max-dirty %d would hold unsaved changes without a limit: give a size in MiB, at least 10", *given.maxDirtyMiB)
	}
	interval, err := commitInterval(*given.interval)
	if err != nil {
		return mountPlan{}, usageError{err: err}
	}

	if err := judgeKeyFlag(ref, bucket, keyFile); err != nil {
		return mountPlan{}, err
	}

	return mountPlan{
		source:             given.source,
		ref:                ref,
		listen:             *given.listen,
		export:             *given.export,
		allowRoot:          *given.allowRoot,
		readOnly:           *given.readOnly,
		allowUnconditional: *given.allowUnconditional,
		interval:           interval,
		cacheMiB:           *given.cacheMiB,
		maxDirtyMiB:        *given.maxDirtyMiB,
		keyFile:            keyFile,
		asyncNamespace:     *given.asyncNamespace,
	}, nil
}

// judgeKeyFlag judges the --key-file of the mount, of info and of check, and the path of a
// local bucket, which it judges also without a key file. It opens nothing. ref is what
// parseBucketSpec made of bucket, which is --bucket. An empty keyFile was not given, since
// parseFlags refuses an empty value.
//
// Spec: docs/adr/0069-the-new-backend-answers-each-call-from-one-view-and-a-read-waits-while-the-store-is-away.md §17;
// docs/adr/0070-strata-only-mounts-and-strata-admin-describes-and-checks-a-filesystem.md §1
func judgeKeyFlag(ref bucketRef, bucket, keyFile string) error {
	if keyFile != "" && os.IsPathSeparator(keyFile[len(keyFile)-1]) {
		return usageErrorf("--key-file %s names a directory; give the path of a file", strconv.QuoteToASCII(keyFile))
	}
	if err := judgeBucketPath(ref, bucket); err != nil {
		return err
	}
	if keyFile == "" || ref.localDir == "" {
		return nil
	}
	inside, err := keyFileInBucket(ref.localDir, keyFile, false)
	if err != nil {
		return fmt.Errorf("strata cannot tell whether --key-file %s is inside the directory of the bucket: %w", strconv.QuoteToASCII(keyFile), err)
	}
	if inside {
		return usageErrorf("--key-file %s is inside the directory of the bucket, so whoever can read the bucket would have the key; choose another place", strconv.QuoteToASCII(keyFile))
	}
	return nil
}

// adviseKeyFlag adds to err, with which a filesystem could not be opened, the flag that
// gives the key, if that is what is missing. The policy does not know the flags. It returns
// every other err as it is, and so nil for nil (ADR 0069 §20).
func adviseKeyFlag(err error) error {
	if errors.Is(err, policy.ErrKeyMissing) {
		return fmt.Errorf("%w; give --key-file PATH", err)
	}
	return err
}

// options is what bucketfs.Open gets. key is nil without --key-file.
//
// Encrypted comes from the command line alone and never from the bucket, so that whoever
// can write the bucket cannot turn encryption off (ADR 0062 §10). cacheBytes converts
// --max-dirty too, since a count that is too large must not wrap there either.
//
// Spec: docs/adr/0069-the-new-backend-answers-each-call-from-one-view-and-a-read-waits-while-the-store-is-away.md §16, §18
func (p mountPlan) options(objects volume.Objects, key *seal.Key, log *slog.Logger) bucketfs.Options {
	return bucketfs.Options{
		Objects:            objects,
		Encrypted:          p.keyFile != "",
		Key:                key,
		ReadOnly:           p.readOnly,
		AllowUnconditional: p.allowUnconditional,
		Label:              createLabel(),
		CacheBytes:         cacheBytes(p.cacheMiB),
		MaxDirty:           cacheBytes(p.maxDirtyMiB),
		Interval:           p.interval,
		AsyncNamespace:     p.asyncNamespace,
		TakePermit:         sunrpc.TakePermit,
		ReturnPermit:       sunrpc.ReturnPermit,
		Log:                log,
	}
}

// runMount mounts the filesystem and serves it until ctx ends, a signal comes or serving
// fails. It does steps 4 to 12 of ADR 0069 §16, and then the stop of §19. It prints the
// mount command to stderr, and returns every error without printing it.
//
// It is a straight line, in which no variable says which step runs. So there is no machine
// for it (ADR 0069 §25, exemption E35).
//
// Spec: docs/adr/0069-the-new-backend-answers-each-call-from-one-view-and-a-read-waits-while-the-store-is-away.md §16, §19, §20, §25
//
// TLA+: docs/tla/NfsDurability.tla Init
func runMount(ctx context.Context, p mountPlan, stderr io.Writer, log *slog.Logger) (err error) {
	// No signal is caught yet: no context ends the read of a file, and the key file can lie
	// on a network disk that hangs.
	var key *seal.Key
	if p.keyFile != "" {
		if key, err = readKeyFile(p.keyFile, uint32(os.Geteuid()), nil); err != nil {
			return err
		}
	}
	// Called once on each path from here. Without a key it does nothing.
	destroy := func() {
		if key != nil {
			destroyKey(log, key)
		}
	}

	objects, err := openExisting(p.ref, p.source)
	if err != nil {
		destroy()
		return p.explainStore(err)
	}

	// These are released only after the stop below, since a defer that comes first runs
	// last. So a second signal changes nothing.
	ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stop()
	// Without this, Go ends the program at a write to a broken pipe on descriptor 1 or 2, so
	// a line of the log could end strata before the last changes are stored. Nobody reads
	// the channel, and the signal is dropped once it is full.
	brokenPipe := make(chan os.Signal, 1)
	signal.Notify(brokenPipe, syscall.SIGPIPE)
	defer signal.Stop(brokenPipe)

	mounted, err := bucketfs.Open(ctx, p.options(objects, key, log))
	destroy()
	if err != nil {
		return p.explainOpen(err)
	}

	// Nothing from here to the defer below returns, so every return after Open goes through
	// the stop.
	serveCtx, cancelServing := context.WithCancel(ctx)

	rpc := sunrpc.NewServer(log)
	rpc.Register(nfs.ProgramNFS, nfs.VersionNFS, nfs.NewServer(mounted, mounted.WriteVerf(), log, nfs.AllowRoot(p.allowRoot)))
	rpc.Register(nfs.ProgramMount, nfs.VersionMount, nfs.NewMountServer(mounted, p.export, log))

	defer func() {
		endServing := func() {
			// Only logged: the calls that were cut got no answer, and the last commit
			// decides the exit status.
			if e := stopServing(cancelServing, rpc.Shutdown, drainTimeout); e != nil {
				log.Warn("shutdown did not drain within its bound", "err", e)
			}
		}
		err = finalCommit(err, endServing, mounted.Close)
		if err == nil {
			log.Info("clean shutdown")
		}
	}()

	// Not with ctx, since a signal ends no step from here to the serving. The record comes
	// before the mount command, so that a warning is read before anyone mounts.
	rootAttr, err := mounted.GetAttr(context.Background(), mounted.Root())
	if err != nil {
		return fmt.Errorf("root directory: %w", err)
	}
	logRootSquash(log, p.allowRoot, rootAttr.UID)

	ln, err := net.Listen("tcp", p.listen)
	if err != nil {
		return fmt.Errorf("listen on %s: %w", p.listen, err)
	}
	defer ln.Close()

	host, port, _ := net.SplitHostPort(ln.Addr().String())
	printMountInstructions(stderr, host, port, p.export, p.readOnly)

	// Serve returns nil exactly if its context has ended. If that was before now, it is not
	// called, so that no connection is accepted only to be cut.
	if ctx.Err() == nil {
		if err := rpc.Serve(serveCtx, ln); err != nil {
			log.Error("serving failed, committing", "err", err)
			return fmt.Errorf("serve: %w", err)
		}
	}
	log.Info("shutting down, committing", "limit", drainTimeout+shutdownTimeout)
	return nil
}

// explainStore is what the operator reads of err, with which the bucket could not be
// opened (ADR 0069 §20).
func (p mountPlan) explainStore(err error) error {
	if p.ref.localDir != "" && errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf(`the directory %s of the bucket does not exist; check the path, or make a filesystem there with "strata admin create"`, strconv.QuoteToASCII(p.ref.localDir))
	}
	return fmt.Errorf("bucket: %w", err)
}

// explainOpen is what the operator reads of err, with which bucketfs.Open failed. That
// package does not know the flags (ADR 0069 §17, §20).
func (p mountPlan) explainOpen(err error) error {
	var tooSmall *bucketfs.MaxDirtyError
	if errors.As(err, &tooSmall) {
		// Rounded up, since the value that the text names must be enough.
		least := (tooSmall.Least + 1<<20 - 1) >> 20
		return fmt.Errorf("--max-dirty %d is too small for this filesystem: give at least %d", p.maxDirtyMiB, least)
	}
	return adviseKeyFlag(err)
}
