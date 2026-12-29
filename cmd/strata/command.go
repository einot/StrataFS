package main

// The commands, which read a bucket and never write it. None of them mounts
// it, so one can run beside a mount.
//
// Spec: docs/adr/0046-admin-commands-read-the-bucket-and-never-write-it.md §1, §2, §3, §4, §5, §7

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

// commandTitles gives each command the first line of its help.
var commandTitles = map[string]string{
	"info":      "show the filesystem in a bucket",
	"snapshots": "list the snapshots in a bucket",
	"verify":    "check the files in a bucket for lost or damaged chunks",
}

// splitCommand returns the command and its arguments, or "" and args.
//
// A first argument that does not begin with "-" is the command, an empty one
// included, so that a stray word never starts a writable mount (ADR 0046 §1).
func splitCommand(args []string) (name string, rest []string) {
	if len(args) == 0 || strings.HasPrefix(args[0], "-") {
		return "", args
	}
	return args[0], args[1:]
}

// runCommand runs one command and returns the exit status.
//
// Spec: docs/adr/0046-admin-commands-read-the-bucket-and-never-write-it.md §1, §5
func runCommand(ctx context.Context, name string, args []string, stdout, stderr io.Writer) int {
	damaged, err := execCommand(ctx, name, args, stdout, stderr)
	if err != nil {
		fmt.Fprintln(stderr, "strata: "+escapeText(err.Error()))
		var usage usageError
		if errors.As(err, &usage) {
			help := mountName
			if _, ok := commandTitles[name]; ok {
				help = commandName(name)
			}
			fmt.Fprintf(stderr, "Run \"%s --help\" to list the flags.\n", help)
			return 2
		}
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
func commandName(name string) string { return mountName + " " + name }

// execCommand reads the command's flags, opens the bucket and runs the command.
// Everything that can be judged from the command line is judged before the
// bucket is opened, so a refused command line opens nothing. damaged says that
// a printed line reports damage.
//
// Spec: docs/adr/0059-a-line-from-gos-standard-logger-becomes-a-warning-that-shows-none-of-its-text.md §3;
// docs/adr/0076-a-flag-for-the-store-needs-an-s3-bucket-and-an-endpoint-names-only-a-server.md §3
func execCommand(ctx context.Context, name string, args []string, stdout, stderr io.Writer) (damaged bool, err error) {
	if _, ok := commandTitles[name]; !ok {
		return false, usageErrorf("unknown command %q: the commands are info, snapshots and verify", name)
	}

	flags := flag.NewFlagSet(commandName(name), flag.ContinueOnError)
	source := registerBucketFlags(flags)
	var verify blobfs.VerifyOptions
	if name == "verify" {
		flags.BoolVar(&verify.All, "all", false, "check the files of the older snapshots too")
		flags.BoolVar(&verify.Contents, "contents", false, "fetch every chunk and check its contents, which downloads all the data")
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
		return false, usageError{err}
	}
	if err := judgeStoreFlags(ref, source); err != nil {
		return false, err
	}
	r, err := openReader(ref, source)
	if err != nil {
		return false, fmt.Errorf("bucket: %w", err)
	}

	switch name {
	case "info":
		return false, runInfo(ctx, r, *source.bucket, stdout)
	case "verify":
		return runVerify(ctx, r, verify, log, stdout)
	}
	return runSnapshots(ctx, r, log, stdout)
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

// runSnapshots prints one line for each snapshot that blobfs.Snapshots reports,
// as soon as it is reported. damaged says that a line reports damage.
//
// Spec: docs/adr/0046-admin-commands-read-the-bucket-and-never-write-it.md §2, §5
func runSnapshots(ctx context.Context, r store.Reader, log *slog.Logger, stdout io.Writer) (damaged bool, err error) {
	skipped, err := blobfs.Snapshots(ctx, r, func(s blobfs.SnapshotInfo) error {
		created, inodes := unknown, unknown
		switch s.Check {
		case blobfs.CheckDamaged, blobfs.CheckMissing:
			damaged = true
		default:
			created, inodes = s.Created.UTC().Format(timeLayout), strconv.Itoa(s.Inodes)
		}
		// A missing one is the error that the command ends with.
		if s.Check == blobfs.CheckDamaged {
			log.Warn("snapshot is damaged", "key", s.Key, "err", s.Err)
		}
		current := "no"
		if s.Current {
			current = "yes"
		}
		_, err := fmt.Fprintf(stdout, "epoch=%d created=%s inodes=%s check=%s current=%s key=%s\n",
			s.Epoch, created, inodes, s.Check, current, strconv.QuoteToASCII(s.Key))
		return err
	})
	if skipped.Pruned > 0 {
		log.Info("snapshots were pruned while they were being listed", "count", skipped.Pruned)
	}
	if skipped.Other > 0 {
		log.Info("keys under snapshots/ are not a snapshot's", "count", skipped.Other)
	}
	return damaged, err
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

// writeCommandHelp writes what the command's --help prints, flags being the
// flags it lists.
func writeCommandHelp(w io.Writer, name string, flags *flag.FlagSet) error {
	full := commandName(name)
	damage := "the root pointer or a snapshot is lost or damaged"
	if name == "verify" {
		damage = "the root pointer, a snapshot or a chunk is lost or damaged"
	}
	if _, err := fmt.Fprintf(w, `%s - %s

It reads the bucket and writes nothing, so it can run beside a mount.

Usage:
  %s --bucket BUCKET [flags]

Exit status:
  0  no damage was found
  1  strata cannot tell: no filesystem, an unknown format or an error
  2  the command line is wrong
  3  %s

%s`, full, commandTitles[name], full, damage, flagsIntro); err != nil {
		return err
	}
	return writeFlags(w, flags)
}
