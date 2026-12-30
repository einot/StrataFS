package main

// strata admin and its commands. None of them mounts the bucket. create makes a
// filesystem, and is in create.go. info and check read one of bucket format 3 and
// never write to the bucket, so they can run beside a mount; what they do with an
// open bucket is in inspect.go. test-store writes probe objects of its own, and
// deletes them.
//
// Spec: docs/adr/0070-strata-only-mounts-and-strata-admin-describes-and-checks-a-filesystem.md §1, §2, §7, §8, §13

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

	"strata/internal/inspect"
	"strata/internal/store"
)

// adminWord is the first argument of every command line that does not mount.
const adminWord = "admin"

// commandTitles gives each command the first line of its help.
var commandTitles = map[string]string{
	"create":     "make a filesystem in an empty bucket",
	"info":       "show the filesystem in a bucket",
	"check":      "check a filesystem for lost or damaged blocks",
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
	case "create":
		return commandErrorf(`"strata create" is now "strata admin create"`)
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
		err = commandErrorf(`"strata admin" needs a command: create, info, check or test-store`)
	case args[0] == "--help", args[0] == "-h":
		_, err = io.WriteString(stdout, adminHelp)
	case len(rest) == len(args):
		err = commandErrorf(`a command comes first, as in "strata admin info --bucket BUCKET"`)
	case !known:
		err = commandErrorf("unknown command %q: the commands are create, info, check and test-store", adminWord+" "+name)
	case name == "create":
		return runCreate(ctx, rest, stdout, stderr, processCreateEnv())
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

// runCommand runs info, check or test-store and returns the exit status.
//
// Spec: docs/adr/0070-strata-only-mounts-and-strata-admin-describes-and-checks-a-filesystem.md §1, §2, §7
func runCommand(ctx context.Context, name string, args []string, stdout, stderr io.Writer) int {
	damaged, err := execCommand(ctx, name, args, stdout, stderr)
	if err != nil && printError(stderr, err, commandName(name)) {
		return 2
	}
	return commandStatus(damaged, err)
}

// commandStatus returns the exit status of a command whose command line was
// accepted. damaged says that a printed line reports damage, and err is what
// the command ended with, which for a check that is not complete is never nil.
// Damage counts even in a run that an error cut short (ADR 0070 §7).
func commandStatus(damaged bool, err error) int {
	switch {
	case damaged, inspect.IsDamage(err):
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
// docs/adr/0070-strata-only-mounts-and-strata-admin-describes-and-checks-a-filesystem.md §1, §2, §8;
// docs/adr/0076-a-flag-for-the-store-needs-an-s3-bucket-and-an-endpoint-names-only-a-server.md §3
func execCommand(ctx context.Context, name string, args []string, stdout, stderr io.Writer) (damaged bool, err error) {
	flags := flag.NewFlagSet(commandName(name), flag.ContinueOnError)
	source := registerBucketFlags(flags)
	var (
		keyFile            string
		contents           bool
		memoryMiB          int
		allowUnconditional bool
	)
	switch name {
	case "info":
		flags.StringVar(&keyFile, "key-file", "", keyFileUsage)
	case "check":
		flags.StringVar(&keyFile, "key-file", "", keyFileUsage)
		flags.BoolVar(&contents, "contents", false, "fetch every chunk and check its contents, which downloads all the data")
		flags.IntVar(&memoryMiB, "memory", 1024, "the most memory to plan for, in `MiB`, from 512 to 65536")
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
		if err := judgeBucketPath(ref, *source.bucket); err != nil {
			return false, err
		}
		// Not by openFilesystem, since the probes write. A directory that does not
		// exist is refused all the same, and not made.
		s, err := openExisting(ref, source)
		if err != nil {
			return false, fmt.Errorf("bucket: %w", err)
		}
		return false, runCheck(ctx, s, stdout, allowUnconditional)
	}

	if name == "check" {
		if err := judgeMemory(memoryMiB); err != nil {
			return false, err
		}
	}
	if err := judgeKeyFlag(ref, *source.bucket, keyFile); err != nil {
		return false, err
	}
	if name == "check" {
		memory := int64(memoryMiB) << 20
		restoreLimit := limitMemory(memory)
		defer restoreLimit()
		return runInspectCheck(ctx, ref, source, keyFile, contents, memory, log, stdout)
	}
	return false, runInfo(ctx, ref, source, keyFile, log, stdout)
}

// openExisting opens the bucket and creates nothing. For a local directory that
// does not exist, the error matches fs.ErrNotExist. It returns a nil interface
// on every error.
func openExisting(ref bucketRef, source bucketFlags) (store.Store, error) {
	if ref.localDir != "" {
		l, err := store.OpenLocal(ref.localDir)
		if err != nil {
			return nil, err
		}
		return l, nil
	}
	return openS3(ref.s3Bucket, *source.endpoint, *source.region, envCredentials(), *source.pathStyle)
}

// escapeText returns s with each character that is a control character or
// outside ASCII written as its Go escape. An error can hold text that the
// bucket chose, and a terminal would act on it (ADR 0070 §7).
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
const adminHelp = `strata admin - make, describe and check a filesystem, and test a store

Usage:
  strata admin COMMAND --bucket BUCKET [flags]

Commands:
  create       make a filesystem in an empty bucket
  info         show the filesystem in a bucket
  check        check a filesystem for lost or damaged blocks
  test-store   test whether a store supports what strata needs

create writes a new filesystem, and refuses a bucket that already holds
something. info and check read the bucket and write nothing. test-store writes
probe objects under strata-check/, and deletes them at the end.
Run "strata admin COMMAND --help" for a command's flags.
`

// writeCommandHelp writes what the --help of info, check or test-store prints,
// flags being the flags it lists. create has its own (writeCreateHelp).
func writeCommandHelp(w io.Writer, name string, flags *flag.FlagSet) error {
	about := "It reads the bucket and writes nothing, so it can run beside a mount."
	statuses := `  0  no damage was found
  1  strata cannot tell: no filesystem, a wrong key, an unknown format or an error
  2  the command line is wrong
  3  strata-config, fsinfo or the root directory is damaged or lost`
	switch name {
	case "check":
		statuses = `  0  everything was looked at, and no damage was found
  1  strata cannot tell: no filesystem, a wrong key, an unknown format, an error, or a check that is not complete
  2  the command line is wrong
  3  something is damaged or lost`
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
