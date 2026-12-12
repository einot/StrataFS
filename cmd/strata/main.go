// Command strata mounts an S3-backed filesystem by serving NFSv3 on loopback.
//
// The whole filesystem lives in one bucket. See the blobfs package for the
// object layout and the commit protocol.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"math"
	"net"
	"os"
	"os/signal"
	"runtime"
	"strings"
	"syscall"
	"time"

	"strata/internal/blobfs"
	"strata/internal/nfs"
	"strata/internal/policy"
	"strata/internal/store"
	"strata/internal/sunrpc"
)

// main exits with status 1 when run fails, the final commit's failure
// included (ADR 0016 §2).
//
// TLA+: docs/tla/NfsDurability.tla Exit
func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "strata: "+err.Error())
		os.Exit(1)
	}
}

// shutdownTimeout bounds the final commit (ADR 0016 §3).
const shutdownTimeout = 60 * time.Second

// drainTimeout bounds the drain before the final commit (ADR 0033 §2).
const drainTimeout = 10 * time.Second

// run serves until a signal or a failed Serve, and then shuts down cleanly:
// it ends serving, draining the server and waiting for the committer, and
// then makes the final commit, which closes the mount.
//
// Spec: docs/adr/0033-a-clean-shutdown-answers-no-call-after-its-final-commit.md §3, §6;
// docs/adr/0035-the-binary-names-the-build-that-made-it.md §3, §4;
// docs/adr/0036-bucket-names-a-whole-bucket-and-read-only-creates-nothing.md §4
//
// TLA+: docs/tla/NfsDurability.tla Init
func run() (err error) {
	var (
		bucketFlag = flag.String("bucket", "", "bucket holding the filesystem: s3://BUCKET, with no key prefix, or a local directory path")
		endpoint   = flag.String("endpoint", "", "S3 endpoint URL (default: AWS for the given region)")
		region     = flag.String("region", "us-east-1", "S3 region")
		pathStyle  = flag.Bool("path-style", false, "use path-style S3 addressing (required by MinIO and most S3-compatible servers)")

		readOnly = flag.Bool("read-only", false, "refuse all modifications")
		check    = flag.Bool("check", false, "probe the endpoint for the S3 behaviour strata needs, then exit; it writes and deletes probe objects, so not with -read-only")

		listen    = flag.String("listen", "127.0.0.1:20490", "address to serve NFS on")
		export    = flag.String("export", "/", "exported path clients mount")
		chunkKiB  = flag.Int("chunk-size", 1024, "chunk size in KiB")
		cacheMiB  = flag.Int("cache", 256, "chunk cache size in MiB")
		interval  = flag.Duration("commit-interval", 5*time.Second, "how often to commit the namespace")
		retention = flag.Int("snapshot-retention", 10, "superseded namespace snapshots to keep (-1 keeps all)")
		maxDirty  = flag.Int("max-dirty", 256, "maximum buffered write data in MiB before writes are held for a commit (0 or less: no limit)")

		verifyChunks = flag.Bool("verify-chunks", true, "verify each chunk fetched from the bucket against the hash that names it")

		allowUnconditional = flag.Bool("allow-unconditional-root", false, "let a commit write the root pointer unconditionally when the store answers its conditional write with HTTP 501; a second mount of the bucket then goes undetected, so run exactly one")

		allowRoot = flag.Bool("allow-root", false, "honour a client's claim to be uid or gid 0 instead of treating it as nobody (65534); anyone who can reach the port can then act as root in this filesystem. Unrelated to -allow-unconditional-root")

		uidFlag = flag.Int("uid", -1, "owner uid for a new filesystem (default: current user)")
		gidFlag = flag.Int("gid", -1, "owner gid for a new filesystem (default: current user)")

		verbose = flag.Bool("v", false, "verbose logging")

		showVersion = flag.Bool("version", false, "print the version, commit and Go toolchain of this build, then exit")
	)
	flag.Usage = usage
	flag.Parse()

	// Before the logger and before any other flag is judged, so that a script
	// can ask any host's binary for its build without a bucket (ADR 0035 §3).
	if *showVersion {
		_, err := fmt.Fprintln(os.Stdout, currentBuild())
		return err
	}

	level := slog.LevelInfo
	if *verbose {
		level = slog.LevelDebug
	}
	log := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: level}))
	// First, so that even a run refused for a bad flag names its build in its
	// log (ADR 0035 §4).
	logBuild(log, currentBuild())

	if *bucketFlag == "" {
		flag.Usage()
		return errors.New("-bucket is required")
	}

	// Judged before the store is opened, so that a refused -bucket, a refused
	// -read-only with -check, or a refused -chunk-size, -commit-interval, -uid
	// or -gid creates and contacts nothing, -check and -read-only included,
	// even for a bucket whose filesystem the owner flags would never touch
	// (ADR 0008 §5, ADR 0009 §3, ADR 0010 §5, ADR 0036 §4).
	ref, err := parseBucketSpec(*bucketFlag)
	if err != nil {
		return err
	}
	if err = modeConflict(*readOnly, *check); err != nil {
		return err
	}
	chunkSize, err := chunkSizeBytes(*chunkKiB)
	if err != nil {
		return err
	}
	commitEvery, err := commitInterval(*interval)
	if err != nil {
		return err
	}
	uid, gid := currentIDs()
	uid, err = ownerID("-uid", *uidFlag, uid)
	if err != nil {
		return err
	}
	gid, err = ownerID("-gid", *gidFlag, gid)
	if err != nil {
		return err
	}

	creds := store.Credentials{
		AccessKeyID:     os.Getenv("AWS_ACCESS_KEY_ID"),
		SecretAccessKey: os.Getenv("AWS_SECRET_ACCESS_KEY"),
		SessionToken:    os.Getenv("AWS_SESSION_TOKEN"),
	}

	bucket, err := openStore(ref, *readOnly, *endpoint, *region, creds, *pathStyle)
	if err != nil {
		return fmt.Errorf("bucket: %w", err)
	}

	if *check {
		return runCheck(context.Background(), bucket, os.Stdout, *allowUnconditional)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	fs, err := blobfs.New(ctx, blobfs.Config{
		Store:             bucket,
		ChunkSize:         chunkSize,
		CacheBytes:        cacheBytes(*cacheMiB),
		CommitInterval:    commitEvery,
		OwnerUID:          uid,
		OwnerGID:          gid,
		ReadOnly:          *readOnly,
		SnapshotRetention: *retention,
		MaxDirtyBytes:     maxDirtyBytes(*maxDirty),

		AllowUnconditionalRoot: *allowUnconditional,

		SkipChunkVerification: !*verifyChunks,
		Log:                   log,
	})
	if err != nil {
		return err
	}

	// Nothing from here to the defer below returns, so every return after New
	// makes the final commit, a failure to listen or serve included, and
	// nothing written before it is left uncommitted (ADR 0016 §2). The server
	// and the committer exist before the defer, so that ending serving can
	// drain the one and wait for the other before the final commit (ADR 0033
	// §3, §6).
	serveCtx, cancelServing := context.WithCancel(ctx)

	rpc := sunrpc.NewServer(log)
	rpc.Register(nfs.ProgramNFS, nfs.VersionNFS, nfs.NewServer(fs, fs.WriteVerf(), log, nfs.AllowRoot(*allowRoot)))
	rpc.Register(nfs.ProgramMount, nfs.VersionMount, nfs.NewMountServer(fs, *export, log))

	ran := make(chan struct{})
	go func() {
		fs.Run(serveCtx)
		close(ran)
	}()

	// It runs before stop, so a second signal stays caught until the commit is
	// done. A drain that reaches its bound is logged, not an exit error: the
	// calls it cut were never answered, and the final commit's outcome decides
	// the exit status (ADR 0033 Assumption 10).
	defer func() {
		endServing := func() {
			if e := stopServing(cancelServing, rpc.Shutdown, ran, drainTimeout); e != nil {
				log.Warn("shutdown did not drain within its bound", "err", e)
			}
		}
		err = finalCommit(err, endServing, fs.Close)
		if err == nil {
			epoch, inodes, hits, misses, _ := fs.Stats()
			log.Info("clean shutdown", "epoch", epoch, "inodes", inodes, "cache_hits", hits, "cache_misses", misses)
		}
	}()

	// Past the defer, since it can return, and before the mount command is
	// printed, so that a warning is read before anyone mounts (ADR 0043 §3).
	rootAttr, err := fs.GetAttr(context.Background(), fs.Root())
	if err != nil {
		return fmt.Errorf("root directory: %w", err)
	}
	logRootSquash(log, *allowRoot, rootAttr.UID)

	ln, err := net.Listen("tcp", *listen)
	if err != nil {
		return fmt.Errorf("listen on %s: %w", *listen, err)
	}
	defer ln.Close()

	host, port, _ := net.SplitHostPort(ln.Addr().String())
	printMountInstructions(host, port, *export, *readOnly)

	errCh := make(chan error, 1)
	go func() { errCh <- rpc.Serve(serveCtx, ln) }()

	select {
	case <-ctx.Done():
		log.Info("shutting down, committing")
		return nil
	case e := <-errCh:
		if e == nil {
			log.Info("shutting down, committing")
			return nil
		}
		log.Error("serving failed, committing", "err", e)
		return fmt.Errorf("serve: %w", e)
	}
}

// logRootSquash logs whether a client's claim to be root is honoured, and, when
// it is not, warns if rootOwner, the root directory's owner, is uid 0: nobody
// can then act as its owner, and the record says how to change that. The
// attribute goes on the record rather than the logger, so that nothing logged
// later carries it.
//
// Spec: docs/adr/0043-a-claim-to-be-root-is-squashed-unless-the-operator-allows-it.md §3
func logRootSquash(log *slog.Logger, allowRoot bool, rootOwner uint32) {
	if allowRoot {
		log.Warn("root squash is off (-allow-root): anyone who can reach the port can act as root in this filesystem")
		return
	}
	log.Info("root squash is on: a client claiming uid or gid 0 acts as nobody", "nobody", policy.Nobody)
	if rootOwner == 0 {
		log.Warn("the root directory belongs to uid 0, whom no client can act as: to give it another owner, start strata once with -allow-root and chown it through the mount")
	}
}

// finalCommit ends serving and then makes the final commit, whatever cause is,
// and returns cause joined with the commit's failure, if any. The commit gets
// a context of its own, bounded by shutdownTimeout, because the one serving
// ran under is cancelled by then. It logs nothing, leaving that to run (ADR
// 0016 §3).
//
// TLA+: docs/tla/NfsDurability.tla FinalCommit
func finalCommit(cause error, endServing func(), sync func(context.Context) error) error {
	endServing()
	ctx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()
	if err := sync(ctx); err != nil {
		return errors.Join(cause, fmt.Errorf("final commit: %w", err))
	}
	return errors.Join(cause)
}

// stopServing ends serving before the final commit (ADR 0033 §3). It calls
// cancel, which stops Serve accepting and the committer ticking; then
// shutdown, under a context bounded by bound; then waits, within that same
// bound, for ran to close, which says the committer has returned. It returns
// shutdown's error joined with one wrapping the context's error if ran had
// not closed by then, so nil exactly when the drain ended in time and the
// committer returned. It logs nothing, leaving that to run.
//
// Spec: docs/adr/0033-a-clean-shutdown-answers-no-call-after-its-final-commit.md §3, §6
//
// TLA+: docs/tla/NfsDurability.tla StopDispatch, CommitterStop, FinalCommit
func stopServing(cancel func(), shutdown func(context.Context) error, ran <-chan struct{}, bound time.Duration) error {
	cancel()
	ctx, stop := context.WithTimeout(context.Background(), bound)
	defer stop()
	shutdownErr := shutdown(ctx)

	var waitErr error
	select {
	case <-ran:
	case <-ctx.Done():
		// Both can be ready at once; a committer that returned in time is not
		// reported late.
		select {
		case <-ran:
		default:
			waitErr = fmt.Errorf("the committer had not returned: %w", ctx.Err())
		}
	}
	return errors.Join(shutdownErr, waitErr)
}

// maxDirtyBytes converts -max-dirty, in MiB, to Config.MaxDirtyBytes.
//
// Zero or less means no limit, which Config spells as a negative value, since
// its zero selects the default. A count too large to express in bytes is a
// limit no workload could reach, so it maps to no limit too rather than
// wrapping into a small one. Converting before comparing keeps the constant
// representable where int is 32 bits (ADR 0003 §1, Assumptions 16 and 17).
func maxDirtyBytes(mib int) int64 {
	if mib <= 0 || int64(mib) > math.MaxInt64>>20 {
		return -1
	}
	return int64(mib) << 20
}

// chunkSizeBytes converts -chunk-size, in KiB, to Config.ChunkSize.
//
// A count no uint32 can hold in bytes, or a negative one, is refused rather
// than clamped or wrapped: a new filesystem keeps its chunk size for good, so
// any substitute would be one the operator did not ask for. Zero passes
// through for New to take as the default, and 1 to 3 KiB are left to New,
// which owns the least size it accepts. Converting before comparing keeps the
// constant representable where int is 32 bits (ADR 0008 §2, §5).
func chunkSizeBytes(kib int) (uint32, error) {
	if kib < 0 || int64(kib) > math.MaxUint32>>10 {
		return 0, fmt.Errorf("-chunk-size %d is out of range: it cannot be negative or more than 4194303 KiB", kib)
	}
	return uint32(kib) * 1024, nil
}

// cacheBytes converts -cache, in MiB, to Config.CacheBytes.
//
// Zero or less is 0, which Config takes as the default, so no negative count
// wraps into a positive bound. A count too large to express in bytes is a
// bound no host reaches, so it maps to math.MaxInt64 rather than wrapping;
// Config has no other spelling for an unbounded cache. Converting before
// comparing keeps the constant representable where int is 32 bits (ADR 0008
// §3).
func cacheBytes(mib int) int64 {
	if mib <= 0 {
		return 0
	}
	if int64(mib) > math.MaxInt64>>20 {
		return math.MaxInt64
	}
	return int64(mib) << 20
}

// commitInterval checks -commit-interval for Config.CommitInterval.
//
// A negative interval is refused rather than clamped or taken as the default:
// no ticker runs at one, and any substitute would be a schedule the operator
// did not ask for. Zero passes through for New to take as the default, and a
// positive interval is used as given, however small, with no floor (ADR 0009
// §3, §4).
func commitInterval(d time.Duration) (time.Duration, error) {
	if d < 0 {
		return 0, fmt.Errorf("-commit-interval %v is negative: give a positive duration, or 0 for the default", d)
	}
	return d, nil
}

// ownerID resolves -uid or -gid to Config.OwnerUID or Config.OwnerGID.
//
// An id is refused rather than wrapped, since 2^32 wrapped is root, and
// 4294967295 is refused too: it is (uid_t)-1, which nothing can give a file
// and a Linux client rejects in any attributes. -1, the default, is the id
// strata runs as, and is refused where the platform reports none, which
// currentIDs spells as 4294967295. Every other negative value has no meaning
// and is refused. Converting before comparing keeps the bound representable
// where int is 32 bits (ADR 0010 §2, §3).
func ownerID(flagName string, given int, current uint32) (uint32, error) {
	// Typed, so that passing it to Errorf does not overflow a 32-bit int.
	const maxID int64 = math.MaxUint32 - 1
	switch g := int64(given); {
	case g >= 0 && g <= maxID:
		return uint32(g), nil
	case g == -1 && current != math.MaxUint32:
		return current, nil
	case g == -1:
		return 0, fmt.Errorf("%s -1 asks for the %s strata runs as, which this platform does not report: give %s an id from 0 to %d", flagName, strings.TrimPrefix(flagName, "-"), flagName, maxID)
	default:
		return 0, fmt.Errorf("%s %d is out of range: give an id from 0 to %d, or -1 for the id strata runs as", flagName, g, maxID)
	}
}

// bucketRef is what -bucket names: an S3 bucket or a local directory.
// Exactly one field is non-empty in a bucketRef that parseBucketSpec returns
// with a nil error (ADR 0036 §1).
type bucketRef struct {
	s3Bucket string // the bucket's name, for an s3:// spec
	localDir string // the directory's path, as given, for any other spec
}

// parseBucketSpec reads -bucket's value. It is pure, so that a refused spec
// creates and contacts nothing.
//
// An s3:// spec names a whole bucket: strata has no key prefix, so anything
// after the name, a lone trailing slash included, is refused rather than
// dropped, which used to mount the bucket's root in place of the filesystem
// asked for. Any other spec is a local directory, kept verbatim after one
// leading file:// (ADR 0036 §1).
func parseBucketSpec(spec string) (bucketRef, error) {
	if name, ok := strings.CutPrefix(spec, "s3://"); ok {
		if strings.Contains(name, "/") {
			return bucketRef{}, fmt.Errorf("-bucket %q names something after the bucket: strata keeps one filesystem per bucket and takes no key prefix, so give s3://BUCKET alone", spec)
		}
		if name == "" {
			return bucketRef{}, fmt.Errorf("-bucket %q has no bucket name", spec)
		}
		return bucketRef{s3Bucket: name}, nil
	}
	dir := strings.TrimPrefix(spec, "file://")
	if dir == "" {
		return bucketRef{}, fmt.Errorf("-bucket %q names no directory", spec)
	}
	return bucketRef{localDir: dir}, nil
}

// modeConflict refuses -read-only together with -check: the probe is made of
// writes and deletes, a promise -read-only cannot keep (ADR 0036 §2).
func modeConflict(readOnly, check bool) error {
	if readOnly && check {
		return errors.New("-check writes and deletes probe objects in the bucket, so it cannot run with -read-only: run it without -read-only")
	}
	return nil
}

// openStore turns a bucketRef into a Store. Under readOnly, a local directory
// is opened only if it exists, and nothing is created. It never wraps the
// store in store.ReadOnly, which New does for a read-only mount, and it
// returns a nil interface on every error (ADR 0036 §3).
func openStore(b bucketRef, readOnly bool, endpoint, region string, creds store.Credentials, pathStyle bool) (store.Store, error) {
	if b.s3Bucket != "" {
		if creds.AccessKeyID == "" || creds.SecretAccessKey == "" {
			return nil, errors.New("AWS_ACCESS_KEY_ID and AWS_SECRET_ACCESS_KEY must be set to use an S3 bucket")
		}
		s, err := store.NewS3(store.S3Config{
			Endpoint:  endpoint,
			Bucket:    b.s3Bucket,
			Region:    region,
			Creds:     creds,
			PathStyle: pathStyle,
		})
		if err != nil {
			return nil, err
		}
		return s, nil
	}
	if readOnly {
		l, err := store.OpenLocal(b.localDir)
		if err != nil {
			return nil, fmt.Errorf("-read-only needs an existing directory: %w", err)
		}
		return l, nil
	}
	// Checked before the conversion, so that a failure is a nil interface
	// rather than a typed nil *Local inside a non-nil one.
	l, err := store.NewLocal(b.localDir)
	if err != nil {
		return nil, err
	}
	return l, nil
}

// currentIDs returns the real uid and gid that strata runs as.
//
// It asks the kernel and nothing else: os/user fails under a uid the user
// database does not list, or without cgo and $USER or $HOME, and every such
// failure used to make root the owner. getuid and getgid cannot fail on Linux
// or macOS. The conversion to uint32 restores an id of 2^31 or more where int
// is 32 bits, and turns Windows's -1 into 4294967295, which ownerID reads as
// no id (ADR 0010 §4).
func currentIDs() (uid, gid uint32) {
	return uint32(os.Getuid()), uint32(os.Getgid())
}

// mountOptions returns the options of the mount command strata prints. Any
// goos but "darwin" gets the Linux spelling of the lock options (ADR 0015 §2).
func mountOptions(goos, port string, readOnly bool) []string {
	// nosuid and nodev are there because any local user can reach the server as
	// any uid, root's only under -allow-root, and because the mount can outlive
	// strata: once it exits, any local user can bind its unprivileged port and
	// serve a set-id or device-node file. nosuid stops a set-id program from
	// running with its owner's rights through the mount; nodev stops a device
	// node from being opened through it (README, "Honest limitations"; ADR
	// 0015).
	opts := []string{"vers=3", "tcp", "port=" + port, "mountport=" + port, "noresvport", "hard", "nosuid", "nodev"}
	// We serve NFS but not the separate NLM lock protocol, so the client must
	// be told to keep locking local rather than trying to reach a lock manager
	// that is not there. The option is spelled differently on each platform.
	if goos == "darwin" {
		opts = append(opts, "nolocks", "locallocks")
	} else {
		opts = append(opts, "nolock")
	}
	if readOnly {
		opts = append(opts, "ro")
	}
	return opts
}

func printMountInstructions(host, port, export string, ro bool) {
	fmt.Fprintf(os.Stderr, `
strata is serving NFSv3 on %s:%s

  mkdir -p /tmp/strata-mnt
  sudo mount -t nfs -o %s %s:%s /tmp/strata-mnt

To unmount:

  sudo umount /tmp/strata-mnt

Locking is kept local: strata serves NFS but not the separate NLM protocol.

`, host, port, strings.Join(mountOptions(runtime.GOOS, port, ro), ","), host, export)
}

func usage() {
	fmt.Fprint(os.Stderr, `strata - an S3-backed filesystem served over loopback NFSv3

The whole filesystem lives in one bucket. File contents are stored as chunks
named by the SHA-256 of their bytes, so identical data is stored once and a
modified chunk lands at a new key instead of overwriting the old one. Exactly
one object is ever mutated: a small root pointer, swapped with a conditional
write, which advances the filesystem atomically from one consistent state to
the next.

Usage:
  strata -bucket <bucket> [options]
  strata -version

Examples:
  # A local directory, no credentials needed.
  strata -bucket /tmp/strata

  # AWS S3.
  export AWS_ACCESS_KEY_ID=... AWS_SECRET_ACCESS_KEY=...
  strata -bucket s3://my-filesystem -region eu-west-1

  # An on-premise S3-compatible cluster.
  strata -bucket s3://my-filesystem -endpoint https://objectscale.example.net -path-style

  # Check that an endpoint supports what strata needs, without mounting.
  strata -bucket s3://my-filesystem -endpoint https://objectscale.example.net -path-style -check

Options:
`)
	flag.PrintDefaults()
}
