// Command strata mounts an S3-backed filesystem by serving NFSv3 on loopback.
// The commands under strata admin make, describe and check a filesystem without
// mounting it, and test a store.
//
// The whole filesystem lives in one bucket. See the volume package for the objects
// that open it, and the bucketfs package for the filesystem that is served.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"math"
	"os"
	"runtime"
	"strings"
	"time"

	"strata/internal/policy"
	"strata/internal/store"
)

// main exits with status 2 when the command line is wrong, and with status 1
// when run fails in any other way, the final commit's failure included (ADR
// 0016 §2, ADR 0049).
//
// TLA+: docs/tla/NfsDurability.tla Exit
func main() {
	os.Exit(runMain(os.Args[1:], os.Stdout, os.Stderr))
}

// runMain runs strata with args, which leave out the program's name, and returns the
// exit status. The first argument decides between strata admin and the mount (ADR
// 0070 §1). Every error is printed as one line of ASCII, since it can hold text
// that the bucket chose.
//
// Spec: docs/adr/0051-what-a-bucket-says-is-checked-before-it-is-used.md §6;
// docs/adr/0070-strata-only-mounts-and-strata-admin-describes-and-checks-a-filesystem.md §1
func runMain(args []string, stdout, stderr io.Writer) int {
	// Judged by the argument taken rather than by the name, which is empty for
	// an empty first argument too: that one must not start a mount.
	name, rest := splitCommand(args)
	taken := len(rest) < len(args)
	if taken && name == adminWord {
		return runAdmin(context.Background(), rest, stdout, stderr)
	}

	var err error
	if taken {
		err = refuseWord(name)
	} else {
		err = run(args, stdout, stderr)
	}
	switch {
	case err == nil:
		return 0
	case printError(stderr, err, mountName):
		return 2
	}
	return 1
}

// printError prints err, and a hint after it if err says that the command line is
// wrong, which it reports. flagSet is the name of the FlagSet that the arguments
// were read into; the hint names it unless err has a hint of its own.
func printError(stderr io.Writer, err error, flagSet string) (wrongCommandLine bool) {
	fmt.Fprintln(stderr, "strata: "+escapeText(err.Error()))
	var usage usageError
	if !errors.As(err, &usage) {
		return false
	}
	hint := usage.hint
	if hint == "" {
		hint = `Run "` + flagSet + ` --help" to list the flags.`
	}
	fmt.Fprintln(stderr, hint)
	return true
}

// shutdownTimeout bounds the final commit (ADR 0016 §3).
const shutdownTimeout = 60 * time.Second

// drainTimeout bounds the drain before the final commit (ADR 0033 §2).
const drainTimeout = 10 * time.Second

// run is a command line that does not begin with a command. It does steps 1 to 3 of
// ADR 0069 §16, and runMount does the others.
//
// Spec: docs/adr/0069-the-new-backend-answers-each-call-from-one-view-and-a-read-waits-while-the-store-is-away.md §16, §17;
// docs/adr/0035-the-binary-names-the-build-that-made-it.md §3, §4;
// docs/adr/0049-a-long-flag-takes-two-dashes-and-a-one-letter-flag-takes-one.md;
// docs/adr/0055-each-log-message-is-limited-to-a-burst-of-10-then-one-every-5-s.md §1, §5;
// docs/adr/0059-a-line-from-gos-standard-logger-becomes-a-warning-that-shows-none-of-its-text.md §3;
// docs/adr/0070-strata-only-mounts-and-strata-admin-describes-and-checks-a-filesystem.md §1
func run(args []string, stdout, stderr io.Writer) error {
	flags := flag.NewFlagSet(mountName, flag.ContinueOnError)
	given := registerMountFlags(flags)
	if err := parseFlags(flags, args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return writeHelp(stdout, flags)
		}
		return err
	}

	// Before the logger and before any other flag is judged, so that a script
	// can ask any host's binary for its build without a bucket (ADR 0035 §3).
	if *given.version {
		_, err := fmt.Fprintln(stdout, currentBuild())
		return err
	}

	level := slog.LevelInfo
	if *given.verbose {
		level = slog.LevelDebug
	}
	log := newLogger(stderr, level)
	restoreStdLog := routeStdLog(log)
	defer restoreStdLog()
	// First, so that even a run refused for a bad flag names its build in its
	// log (ADR 0035 §4).
	logBuild(log, currentBuild())

	plan, err := judgeMountFlags(given)
	if err != nil {
		return err
	}
	return runMount(context.Background(), plan, stderr, log)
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
		log.Warn("root squash is off (--allow-root): anyone who can reach the port can act as root in this filesystem")
		return
	}
	log.Info("root squash is on: a client claiming uid or gid 0 acts as nobody", "nobody", policy.Nobody)
	if rootOwner == 0 {
		log.Warn("the root directory belongs to uid 0, whom no client can act as: to give it another owner, start strata once with --allow-root and chown it through the mount")
	}
}

// finalCommit ends serving and then makes the final commit, whatever cause is,
// and returns cause joined with the commit's failure, if any. The commit gets
// a context of its own, bounded by shutdownTimeout, because the one serving
// ran under is cancelled by then. It logs nothing, leaving that to runMount
// (ADR 0016 §3, ADR 0069 §19).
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
// cancel, which stops Serve accepting, and then shutdown, under a context
// bounded by bound. It returns shutdown's error as it is, so nil exactly when
// the drain ended in time. The points go on meanwhile, since a call that still
// runs can wait for one, and the final commit ends them (ADR 0069 §19). It logs
// nothing, leaving that to runMount.
//
// Spec: docs/adr/0033-a-clean-shutdown-answers-no-call-after-its-final-commit.md §3, §6;
// docs/adr/0069-the-new-backend-answers-each-call-from-one-view-and-a-read-waits-while-the-store-is-away.md §19
//
// TLA+: docs/tla/NfsDurability.tla StopDispatch, FinalCommit
func stopServing(cancel func(), shutdown func(context.Context) error, bound time.Duration) error {
	cancel()
	ctx, stop := context.WithTimeout(context.Background(), bound)
	defer stop()
	return shutdown(ctx)
}

// minChunkSize is the least --chunk-size in bytes, which is also the least
// max-chunk that a strata-config can hold (ADR 0062 §6).
const minChunkSize = 4096

// chunkSizeBytes converts the --chunk-size of strata admin create, in KiB, to
// bytes.
//
// A count no uint32 can hold in bytes, or a negative one, is refused rather
// than clamped or wrapped: a new filesystem keeps its chunk size for good, so
// any substitute would be one the operator did not ask for. So is a count below
// minChunkSize, before the store is opened. Zero passes through, and means the
// default. Converting before comparing keeps the constant representable where
// int is 32 bits (ADR 0008 §2, §5).
func chunkSizeBytes(kib int) (uint32, error) {
	if kib < 0 || int64(kib) > math.MaxUint32>>10 {
		return 0, fmt.Errorf("--chunk-size %d is out of range: it cannot be negative or more than 4194303 KiB", kib)
	}
	size := uint32(kib) * 1024
	if size != 0 && size < minChunkSize {
		return 0, fmt.Errorf("--chunk-size %d is too small: give at least %d KiB, or 0 for the default", kib, minChunkSize/1024)
	}
	return size, nil
}

// cacheBytes converts --cache or --max-dirty, in MiB, to bytes.
//
// Zero or less is 0, so no negative count wraps into a positive bound; for
// --cache that is no cache, and judgeMountFlags refuses what neither flag
// allows (ADR 0069 §17). A count too large to express in bytes is a bound no
// host reaches, so it maps to math.MaxInt64 rather than wrapping. Converting
// before comparing keeps the constant representable where int is 32 bits (ADR
// 0008 §3).
func cacheBytes(mib int) int64 {
	if mib <= 0 {
		return 0
	}
	if int64(mib) > math.MaxInt64>>20 {
		return math.MaxInt64
	}
	return int64(mib) << 20
}

// commitInterval checks --commit-interval.
//
// A negative interval is refused rather than clamped or taken as the default:
// no timer runs at one, and any substitute would be a schedule the operator did
// not ask for. Zero passes through, and means the default. A positive interval
// is used as given, however small, with no floor (ADR 0009 §3, §4; ADR 0069
// §17).
func commitInterval(d time.Duration) (time.Duration, error) {
	if d < 0 {
		return 0, fmt.Errorf("--commit-interval %v is negative: give a positive duration, or 0 for the default", d)
	}
	return d, nil
}

// ownerID resolves the --uid or --gid of strata admin create to the owner or the
// group of the new root directory.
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
		return 0, fmt.Errorf("%s -1 asks for the %s strata runs as, which this platform does not report: give %s an id from 0 to %d", flagName, strings.TrimPrefix(flagName, "--"), flagName, maxID)
	default:
		return 0, fmt.Errorf("%s %d is out of range: give an id from 0 to %d, or -1 for the id strata runs as", flagName, g, maxID)
	}
}

// mountName is the name of the mount's FlagSet, which error texts use.
const mountName = "strata"

// errBucketRequired refuses a command line without --bucket.
var errBucketRequired = usageError{err: errors.New("--bucket is required")}

// bucketFlags holds the values of the flags that say which bucket to open and
// how to reach it.
type bucketFlags struct {
	bucket    *string
	endpoint  *string
	region    *string
	pathStyle *bool

	// set is where the flags are defined. It knows which of them were given,
	// also with a default value (ADR 0076 §1).
	set *flag.FlagSet
}

// registerBucketFlags defines those flags in fs. The mount and the commands
// share it, so that the flags cannot drift apart (ADR 0070 §1).
func registerBucketFlags(fs *flag.FlagSet) bucketFlags {
	return bucketFlags{
		bucket:    fs.String("bucket", "", "bucket holding the filesystem: s3://`BUCKET`, with no key prefix, or a local directory path"),
		endpoint:  fs.String("endpoint", "", "S3 endpoint `URL` (default: AWS for the given region)"),
		region:    fs.String("region", "us-east-1", "S3 `REGION`"),
		pathStyle: fs.Bool("path-style", false, "use path-style S3 addressing (required by MinIO and most S3-compatible servers)"),
		set:       fs,
	}
}

// envCredentials reads the S3 credentials from the environment.
func envCredentials() store.Credentials {
	return store.Credentials{
		AccessKeyID:     os.Getenv("AWS_ACCESS_KEY_ID"),
		SecretAccessKey: os.Getenv("AWS_SECRET_ACCESS_KEY"),
		SessionToken:    os.Getenv("AWS_SESSION_TOKEN"),
	}
}

// bucketRef is what --bucket names: an S3 bucket or a local directory.
// Exactly one field is non-empty in a bucketRef that parseBucketSpec returns
// with a nil error (ADR 0036 §1).
type bucketRef struct {
	s3Bucket string // the bucket's name, for an s3:// spec
	localDir string // the directory's path, for a spec that is neither s3:// nor refused (ADR 0067 §6)
}

// parseBucketSpec reads --bucket's value. It is pure, so that a refused spec
// creates and contacts nothing.
//
// An s3:// spec names a whole bucket: strata has no key prefix, so anything
// after the name, a lone trailing slash included, is refused rather than
// dropped, which used to mount the bucket's root in place of the filesystem
// asked for. A spec that begins like a URL of any other scheme than file:// is
// refused, so that a mistyped s3:// does not quietly become a directory
// (ADR 0067 §6). Any other spec is a local directory, kept verbatim after one
// leading file:// (ADR 0036 §1).
func parseBucketSpec(spec string) (bucketRef, error) {
	if name, ok := strings.CutPrefix(spec, "s3://"); ok {
		if strings.Contains(name, "/") {
			return bucketRef{}, fmt.Errorf("--bucket %q names something after the bucket: strata keeps one filesystem per bucket and takes no key prefix, so give s3://BUCKET alone", spec)
		}
		if name == "" {
			return bucketRef{}, fmt.Errorf("--bucket %q has no bucket name", spec)
		}
		return bucketRef{s3Bucket: name}, nil
	}
	// Judged on the value as given, not on what is left after file://, so that
	// file:// can still name a directory whose name looks like a URL.
	if !strings.HasPrefix(spec, "file://") && beginsLikeURL(spec) {
		return bucketRef{}, fmt.Errorf("--bucket %q begins like a URL, and strata knows only s3:// and file://; for a directory with such a name, give ./%s", spec, spec)
	}
	dir := strings.TrimPrefix(spec, "file://")
	if dir == "" {
		return bucketRef{}, fmt.Errorf("--bucket %q names no directory", spec)
	}
	return bucketRef{localDir: dir}, nil
}

// beginsLikeURL reports whether spec starts with a scheme and ":/": an ASCII
// letter, then ASCII letters, digits, '+', '-' or '.'. One slash is enough, so
// that s3:/b is caught too.
func beginsLikeURL(spec string) bool {
	for i := 0; i < len(spec); i++ {
		switch c := spec[i]; {
		case 'a' <= c && c <= 'z', 'A' <= c && c <= 'Z':
		case i > 0 && ('0' <= c && c <= '9' || c == '+' || c == '-' || c == '.'):
		default:
			return i > 0 && strings.HasPrefix(spec[i:], ":/")
		}
	}
	return false
}

// judgeStoreFlags refuses a flag for the store that was given with a local
// directory, and an --endpoint that names more than a server. ref is what
// parseBucketSpec made of source.bucket. The error is a usageError, and never
// repeats the endpoint.
//
// Spec: docs/adr/0076-a-flag-for-the-store-needs-an-s3-bucket-and-an-endpoint-names-only-a-server.md §1, §2, §3
func judgeStoreFlags(ref bucketRef, source bucketFlags) error {
	isGiven := make(map[string]bool)
	source.set.Visit(func(f *flag.Flag) { isGiven[f.Name] = true })

	if ref.localDir == "" {
		if !isGiven["endpoint"] {
			return nil
		}
		if _, err := store.ParseEndpoint(*source.endpoint); err != nil {
			return usageErrorf("--endpoint %w", err)
		}
		return nil
	}

	var given []string
	for _, name := range []string{"endpoint", "region", "path-style"} {
		if isGiven[name] {
			given = append(given, "--"+name)
		}
	}
	if len(given) == 0 {
		return nil
	}
	last := len(given) - 1
	names, verb, leaveOut := given[last], "is", "leave out "+given[last]
	if last > 0 {
		names, verb, leaveOut = strings.Join(given[:last], ", ")+" and "+given[last], "are", "leave them out"
	}
	advice := leaveOut
	if bucket := *source.bucket; canBeBucketName(bucket) {
		advice = "give --bucket s3://" + bucket + ", or " + leaveOut
	}
	return usageErrorf("--bucket %q is a local directory, but %s %s only for an S3 bucket: %s", *source.bucket, names, verb, advice)
}

// canBeBucketName says whether spec, a --bucket that names a local directory,
// can be advised as s3://spec. The advice has no quotes, so spec must be safe to
// print and to type. It is wider than the rules of AWS, since an old bucket or
// another store can have an upper-case letter or a "_" (ADR 0076 §1). A spec
// that begins with file:// fails by its ":".
func canBeBucketName(spec string) bool {
	for i := 0; i < len(spec); i++ {
		switch c := spec[i]; {
		case 'a' <= c && c <= 'z', 'A' <= c && c <= 'Z', '0' <= c && c <= '9':
		case i > 0 && (c == '.' || c == '-' || c == '_'):
		default:
			return false
		}
	}
	return spec != ""
}

// openS3 returns the store for an S3 bucket, and contacts nothing. It returns a
// nil interface on every error (ADR 0036 §3).
func openS3(bucket, endpoint, region string, creds store.Credentials, pathStyle bool) (store.Store, error) {
	if creds.AccessKeyID == "" || creds.SecretAccessKey == "" {
		return nil, errors.New("AWS_ACCESS_KEY_ID and AWS_SECRET_ACCESS_KEY must be set to use an S3 bucket")
	}
	// Checked before the conversion, so that a failure is a nil interface
	// rather than a typed nil *S3 inside a non-nil one.
	s, err := store.NewS3(store.S3Config{
		Endpoint:  endpoint,
		Bucket:    bucket,
		Region:    region,
		Creds:     creds,
		PathStyle: pathStyle,
	})
	if err != nil {
		return nil, err
	}
	return s, nil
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
	// any uid, root's only under --allow-root, and because the mount can outlive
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

func printMountInstructions(w io.Writer, host, port, export string, ro bool) {
	fmt.Fprintf(w, `
strata is serving NFSv3 on %s:%s

  mkdir -p /tmp/strata-mnt
  sudo mount -t nfs -o %s %s:%s /tmp/strata-mnt

To unmount:

  sudo umount /tmp/strata-mnt

Locking is kept local: strata serves NFS but not the separate NLM protocol.

`, host, port, strings.Join(mountOptions(runtime.GOOS, port, ro), ","), host, export)
}

// flagsIntro comes before the list of flags in every help text that has one.
const flagsIntro = `Flags:
A long flag takes two dashes and a one-letter flag takes one. Give a value as
--flag VALUE or --flag=VALUE, or as -f VALUE.

`

// writeHelp writes what --help prints, flags being the flags it lists.
func writeHelp(w io.Writer, flags *flag.FlagSet) error {
	if _, err := io.WriteString(w, `strata - an S3-backed filesystem served over loopback NFSv3

The whole filesystem lives in one bucket. File contents are stored in blocks
named by a hash of their bytes, so identical data is stored once and a modified
block lands at a new key instead of overwriting the old one. Exactly one object
is ever changed: fsinfo, swapped with a conditional write, which advances the
filesystem atomically from one consistent state to the next.

Usage:
  strata --bucket BUCKET [flags]
  strata --version
  strata admin COMMAND --bucket BUCKET [flags]

strata only mounts. All other commands are under "strata admin":
  create       make a filesystem in an empty bucket
  info         show the filesystem in a bucket
  check        check a filesystem for lost or damaged blocks
  test-store   test whether a store supports what strata needs
Run "strata admin COMMAND --help" for a command's flags.

Examples:
  # A local directory, no credentials needed. Make the filesystem once.
  strata admin create --bucket /tmp/strata --no-encryption
  strata --bucket /tmp/strata

  # AWS S3, encrypted. Keep a copy of the key file.
  export AWS_ACCESS_KEY_ID=... AWS_SECRET_ACCESS_KEY=...
  strata admin create --bucket s3://my-filesystem --region eu-west-1 --key-file my.key --generate-key
  strata --bucket s3://my-filesystem --region eu-west-1 --key-file my.key

  # An on-premise S3-compatible cluster.
  strata --bucket s3://my-filesystem --endpoint https://objectscale.example.net --path-style

  # Test whether a store supports what strata needs, without mounting.
  strata admin test-store --bucket s3://my-filesystem --endpoint https://objectscale.example.net --path-style

`+flagsIntro); err != nil {
		return err
	}
	return writeFlags(w, flags)
}
