package main

// strata admin and its commands. None of them mounts the bucket. info and check
// read it and never write it, so they can run beside a mount. test-store writes
// probe objects of its own, and deletes them.
//
// info and check read bucket format 2, for which the rules of ADR 0046 still hold
// (ADR 0070 §13).
//
// Spec: docs/adr/0070-strata-only-mounts-and-strata-admin-describes-and-checks-a-filesystem.md §1, §2, §13;
// docs/adr/0046-admin-commands-read-the-bucket-and-never-write-it.md §2, §3, §4, §5, §7

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"strconv"
	"strings"
	"unicode/utf8"

	"strata/internal/blobfs"
	"strata/internal/store"
)

// adminWord is the first argument of every command line that does not mount.
const adminWord = "admin"

// commandTitles gives each command the first line of its help.
var commandTitles = map[string]string{
	"info":       "show the filesystem in a bucket",
	"check":      "check the files in a bucket for lost or damaged chunks",
	"test-store": "test whether a store supports what strata needs",
}

// snapshotsGone is what strata says of a command that has no new name.
const snapshotsGone = `"strata snapshots" is gone; "strata admin info" lists the older roots that the bucket still holds`

// splitCommand returns the command and its arguments, or "" and args.
//
// A first argument that does not begin with "-" is the command, an empty one
// included, so that a stray word never starts a writable mount (ADR 0070 §1).
func splitCommand(args []string) (name string, rest []string) {
	if len(args) == 0 || strings.HasPrefix(args[0], "-") {
		return "", args
	}
	return args[0], args[1:]
}

// refuseWord refuses a command line whose first argument is word, which is not
// adminWord. What follows the word is not looked at (ADR 0070 §1).
func refuseWord(word string) error {
	switch word {
	case "info":
		return commandErrorf(`"strata info" is now "strata admin info"`)
	case "verify":
		return commandErrorf(`"strata verify" is now "strata admin check"`)
	case "snapshots":
		return commandErrorf(snapshotsGone)
	}
	return commandErrorf(`unknown command %q: strata mounts a bucket, and all other commands are under "strata admin"`, word)
}

// runAdmin runs strata admin with args, which leave out the word admin, and
// returns the exit status.
//
// Spec: docs/adr/0070-strata-only-mounts-and-strata-admin-describes-and-checks-a-filesystem.md §1
func runAdmin(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	name, rest := splitCommand(args)
	_, known := commandTitles[name]
	var err error
	switch {
	case len(args) == 0:
		err = commandErrorf(`"strata admin" needs a command: info, check or test-store`)
	case args[0] == "--help", args[0] == "-h":
		_, err = io.WriteString(stdout, adminHelp)
	case len(rest) == len(args):
		err = commandErrorf(`a command comes first, as in "strata admin info --bucket BUCKET"`)
	case !known:
		err = commandErrorf("unknown command %q: the commands are info, check and test-store", adminWord+" "+name)
	default:
		return runCommand(ctx, name, rest, stdout, stderr)
	}
	switch {
	case err == nil:
		return 0
	case printError(stderr, err, mountName):
		return 2
	}
	return 1
}

// runCommand runs one command of commandTitles and returns the exit status.
//
// Spec: docs/adr/0070-strata-only-mounts-and-strata-admin-describes-and-checks-a-filesystem.md §1, §2;
// docs/adr/0046-admin-commands-read-the-bucket-and-never-write-it.md §5
func runCommand(ctx context.Context, name string, args []string, stdout, stderr io.Writer) int {
	damaged, err := execCommand(ctx, name, args, stdout, stderr)
	if err != nil && printError(stderr, err, commandName(name)) {
		return 2
	}
	return commandStatus(damaged, err)
}

// commandStatus returns the exit status of a command whose command line was
// accepted. damaged says that a printed line reports damage, and err is what
// the command ended with. Damage counts even in a run that an error cut short
// (ADR 0046 §5).
func commandStatus(damaged bool, err error) int {
	switch {
	case damaged, errors.Is(err, blobfs.ErrNamespaceIntegrity), errors.Is(err, blobfs.ErrRootLost):
		return 3
	case err != nil:
		return 1
	}
	return 0
}

// commandName is the name of the command's FlagSet, which texts use.
func commandName(name string) string { return mountName + " " + adminWord + " " + name }

// execCommand reads the command's flags, opens the bucket and runs the command.
// Everything that can be judged from the command line is judged before the
// bucket is opened, so a refused command line opens nothing. damaged says that
// a printed line reports damage.
//
// Spec: docs/adr/0059-a-line-from-gos-standard-logger-becomes-a-warning-that-shows-none-of-its-text.md §3;
// docs/adr/0070-strata-only-mounts-and-strata-admin-describes-and-checks-a-filesystem.md §1, §2;
// docs/adr/0076-a-flag-for-the-store-needs-an-s3-bucket-and-an-endpoint-names-only-a-server.md §3
func execCommand(ctx context.Context, name string, args []string, stdout, stderr io.Writer) (damaged bool, err error) {
	flags := flag.NewFlagSet(commandName(name), flag.ContinueOnError)
	source := registerBucketFlags(flags)
	var verify blobfs.VerifyOptions
	var allowUnconditional bool
	switch name {
	case "check":
		flags.BoolVar(&verify.All, "all", false, "check the files of the older snapshots too")
		flags.BoolVar(&verify.Contents, "contents", false, "fetch every chunk and check its contents, which downloads all the data")
	case "test-store":
		flags.BoolVar(&allowUnconditional, "allow-unconditional-root", false, "test the store for a mount with the same flag: a store that answers a conditional write with HTTP 501 then passes, with a caveat")
	}
	// parseFlags reports help by its error, so the value itself is not needed.
	flags.Bool("help", false, "print this help, then exit")
	if err := parseFlags(flags, args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return false, writeCommandHelp(stdout, name, flags)
		}
		return false, err
	}

	log := slog.New(slog.NewTextHandler(stderr, &slog.HandlerOptions{Level: slog.LevelInfo}))
	restoreStdLog := routeStdLog(log)
	defer restoreStdLog()
	logBuild(log, currentBuild())

	if *source.bucket == "" {
		return false, errBucketRequired
	}
	ref, err := parseBucketSpec(*source.bucket)
	if err != nil {
		return false, usageError{err: err}
	}
	if err := judgeStoreFlags(ref, source); err != nil {
		return false, err
	}

	if name == "test-store" {
		// Not by openReader, since the probes write. A directory that does not
		// exist is refused all the same, and not made.
		s, err := openExisting(ref, source)
		if err != nil {
			return false, fmt.Errorf("bucket: %w", err)
		}
		return false, runCheck(ctx, s, stdout, allowUnconditional)
	}

	r, err := openReader(ref, source)
	if err != nil {
		return false, fmt.Errorf("bucket: %w", err)
	}
	if name == "check" {
		return runVerify(ctx, r, verify, log, stdout)
	}
	return false, runInfo(ctx, r, *source.bucket, stdout)
}

// openReader opens the bucket so that nothing can be written to it or created:
// the store refuses every write, and the type that it is returned as has none
// (ADR 0046 §3). It returns a nil interface on every error.
func openReader(ref bucketRef, source bucketFlags) (store.Reader, error) {
	s, err := openExisting(ref, source)
	if err != nil {
		return nil, err
	}
	return store.ReadOnly{Store: s}, nil
}

// openExisting opens the bucket and creates nothing. For a local directory that
// does not exist, the error matches fs.ErrNotExist. It returns a nil interface
// on every error.
func openExisting(ref bucketRef, source bucketFlags) (store.Store, error) {
	if ref.localDir != "" {
		// Not by openStore, whose error names --read-only, a flag that no
		// command has.
		l, err := store.OpenLocal(ref.localDir)
		if err != nil {
			return nil, err
		}
		return l, nil
	}
	return openStore(ref, true, *source.endpoint, *source.region, envCredentials(), *source.pathStyle)
}

// timeLayout is how the commands print a time, which must be in UTC.
const timeLayout = "2006-01-02T15:04:05Z"

// runInfo prints what blobfs.Inspect finds. bucket is --bucket as it was given.
// When the current snapshot is damaged or missing, it prints what the root
// pointer says, and returns the error.
//
// Spec: docs/adr/0046-admin-commands-read-the-bucket-and-never-write-it.md §2, §5
func runInfo(ctx context.Context, r store.Reader, bucket string, stdout io.Writer) error {
	info, err := blobfs.Inspect(ctx, r)
	if err != nil && info.Format == 0 {
		return err
	}

	var b strings.Builder
	fmt.Fprintf(&b, "bucket=%s format=%d fsid=%d\n", strconv.QuoteToASCII(bucket), info.Format, info.FSID)
	fmt.Fprintf(&b, "epoch=%d committed=%s writer=%s\n",
		info.Epoch, info.Committed.UTC().Format(timeLayout), strconv.QuoteToASCII(info.Writer))
	fmt.Fprintf(&b, "snapshot=%s snapshot-check=%s\n", strconv.QuoteToASCII(info.Snapshot), info.Check)
	if err == nil {
		fmt.Fprintf(&b, "files=%d directories=%d symlinks=%d file-bytes=%d\n",
			info.Files, info.Directories, info.Symlinks, info.FileBytes)
		fmt.Fprintf(&b, "chunk-size=%d chunks=%d chunk-bytes=%d\n", info.ChunkSize, info.Chunks, info.ChunkBytes)
		fmt.Fprintf(&b, "snapshots=%d\n", info.Snapshots)
	}
	if _, werr := io.WriteString(stdout, b.String()); werr != nil {
		if err == nil {
			return werr
		}
		return fmt.Errorf("%w; %w", err, werr)
	}
	return err
}

// escapeText returns s with each character that is a control character or
// outside ASCII written as its Go escape. An error can hold text that the
// bucket chose, and a terminal would act on it (ADR 0046 §5).
func escapeText(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); {
		if c := s[i]; c >= 0x20 && c < 0x7F {
			b.WriteByte(c)
			i++
			continue
		}
		// One byte long for a byte that is not UTF-8, which is then escaped as
		// that byte.
		_, size := utf8.DecodeRuneInString(s[i:])
		q := strconv.QuoteToASCII(s[i : i+size])
		b.WriteString(q[1 : len(q)-1])
		i += size
	}
	return b.String()
}

// adminHelp is what strata admin --help prints.
const adminHelp = `strata admin - describe and check a filesystem, and test a store

Usage:
  strata admin COMMAND --bucket BUCKET [flags]

Commands:
  info         show the filesystem in a bucket
  check        check the files in a bucket for lost or damaged chunks
  test-store   test whether a store supports what strata needs

info and check read the bucket and write nothing. test-store writes probe
objects under strata-check/, and deletes them at the end.
Run "strata admin COMMAND --help" for a command's flags.
`

// writeCommandHelp writes what the command's --help prints, flags being the
// flags it lists.
func writeCommandHelp(w io.Writer, name string, flags *flag.FlagSet) error {
	about := "It reads the bucket and writes nothing, so it can run beside a mount."
	statuses := `  0  no damage was found
  1  strata cannot tell: no filesystem, an unknown format or an error
  2  the command line is wrong
  3  the root pointer or a snapshot is lost or damaged`
	switch name {
	case "check":
		statuses = `  0  no damage was found
  1  strata cannot tell: no filesystem, an unknown format or an error
  2  the command line is wrong
  3  the root pointer, a snapshot or a chunk is lost or damaged`
	case "test-store":
		about = `It writes probe objects under strata-check/ in the bucket, and deletes them at
the end. If a run is interrupted, they stay. Delete everything under
strata-check/ before you create a filesystem in the bucket.`
		statuses = `  0  strata works with this store; read the report for caveats
  1  a required check failed, or the bucket could not be opened
  2  the command line is wrong`
	}
	full := commandName(name)
	if _, err := fmt.Fprintf(w, `%s - %s

%s

Usage:
  %s --bucket BUCKET [flags]

Exit status:
%s

%s`, full, commandTitles[name], about, full, statuses, flagsIntro); err != nil {
		return err
	}
	return writeFlags(w, flags)
}
