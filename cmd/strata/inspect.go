package main

// strata admin info and strata admin check after their flags were judged: how they open the
// filesystem, and how they print what internal/inspect finds. They see the bucket only
// through store.ReadOnly and inspect.Bucket, so nothing here can write to it.
//
// Spec: docs/adr/0070-strata-only-mounts-and-strata-admin-describes-and-checks-a-filesystem.md §1, §3, §7, §8, §13

import (
	"context"
	"encoding/hex"
	"fmt"
	"io"
	"log/slog"
	"os"
	"runtime/debug"
	"strconv"
	"strings"
	"time"

	"strata/internal/block"
	"strata/internal/fsinfo"
	"strata/internal/inode"
	"strata/internal/inspect"
	"strata/internal/seal"
	"strata/internal/store"
)

// progressInterval is the least time between two progress records, and before the first one
// (ADR 0070 §7).
const progressInterval = 10 * time.Second

// The range of --memory in MiB, which is that of inspect.CheckOptions.Memory (ADR 0070 §8).
const (
	minMemoryMiB = 512
	maxMemoryMiB = 65536
)

// judgeMemory judges --memory, before anything is opened (ADR 0070 §1).
func judgeMemory(mib int) error {
	switch {
	case mib < minMemoryMiB:
		return usageErrorf("--memory %d is too small: give at least %d", mib, minMemoryMiB)
	case mib > maxMemoryMiB:
		return usageErrorf("--memory %d is too large: give at most %d, which is 64 GiB", mib, maxMemoryMiB)
	}
	return nil
}

// limitMemory makes the garbage collector work more often before the heap reaches bytes, and
// returns a function that gives the old limit back. By default Go lets the heap grow to about
// twice of what is held. A limit that the operator has set stays (ADR 0070 §8).
func limitMemory(bytes int64) (restore func()) {
	if os.Getenv("GOMEMLIMIT") != "" {
		return func() {}
	}
	old := debug.SetMemoryLimit(bytes)
	return func() { debug.SetMemoryLimit(old) }
}

// openFilesystem reads the key file, if one was given, and opens the filesystem for reading.
// The Description has what was found out before an error.
//
// Spec: docs/adr/0070-strata-only-mounts-and-strata-admin-describes-and-checks-a-filesystem.md §1, §3
func openFilesystem(ctx context.Context, ref bucketRef, source bucketFlags, keyFile string, log *slog.Logger) (*inspect.Filesystem, inspect.Description, error) {
	var key *seal.Key
	if keyFile != "" {
		var err error
		if key, err = readKeyFile(keyFile, uint32(os.Geteuid()), nil); err != nil {
			return nil, inspect.Description{}, err
		}
		// Nothing needs the key once inspect.Open has returned, and nothing but the text of
		// an error is made between that and the end of this function.
		defer destroyKey(log, key)
	}
	s, err := openExisting(ref, source)
	if err != nil {
		return nil, inspect.Description{}, fmt.Errorf("bucket: %w", err)
	}
	f, d, err := inspect.Open(ctx, inspect.Options{
		Bucket:    store.ReadOnly{Store: s},
		Encrypted: keyFile != "",
		Key:       key,
		Log:       log,
	})
	return f, d, adviseKeyFlag(err)
}

// runInfo is strata admin info after its flags were judged. If the filesystem cannot be
// opened, it prints what was found out before, and returns the error.
//
// Spec: docs/adr/0070-strata-only-mounts-and-strata-admin-describes-and-checks-a-filesystem.md §7
func runInfo(ctx context.Context, ref bucketRef, source bucketFlags, keyFile string, log *slog.Logger, stdout io.Writer) error {
	_, d, err := openFilesystem(ctx, ref, source, keyFile, log)
	if d.Config == nil {
		return err
	}
	if _, werr := io.WriteString(stdout, infoLines(*source.bucket, d)); werr != nil {
		if err == nil {
			return werr
		}
		return fmt.Errorf("%w; %w", err, werr)
	}
	return err
}

// infoLines is what strata admin info prints of d, whose Config is not nil. bucket is
// --bucket as it was given.
//
// Spec: docs/adr/0070-strata-only-mounts-and-strata-admin-describes-and-checks-a-filesystem.md §7
func infoLines(bucket string, d inspect.Description) string {
	config := seal.Config(*d.Config)
	encryption, verified := "none", "digest"
	if config.Encrypted {
		encryption, verified = "aes-256-gcm", "key"
	}
	if !d.IsVerified {
		verified = "no"
	}
	var b strings.Builder
	fmt.Fprintf(&b, "bucket=%s format=3 id=%s fsid=%d\n",
		strconv.QuoteToASCII(bucket), hex.EncodeToString(config.ID[:]), config.FilesystemID())
	fmt.Fprintf(&b, "encryption=%s max-chunk=%d compression=%s verified=%s\n",
		encryption, config.MaxChunk, config.Compression, verified)
	if d.Info == nil {
		return b.String()
	}

	info := d.Info
	snapshots, reservation := "none", "none"
	if info.Snapshots != ([256]byte{}) {
		snapshots = "present"
	}
	if info.Reservation.ID != (fsinfo.ID{}) {
		reservation = printedTime(info.Reservation.Since)
	}
	fmt.Fprintf(&b, "level=%d epoch=%d stored=%s writer=%s\n",
		info.Level, info.Epoch, printedTime(info.Time), strconv.QuoteToASCII(info.Label))
	fmt.Fprintf(&b, "inodes=%d used-bytes=%d\n", info.Active.Inodes, info.Active.Bytes)
	fmt.Fprintf(&b, "window=%d keep=%d retained=%d snapshots=%s reservation=%s\n",
		info.Window, info.Keep, len(info.Retained), snapshots, reservation)
	for _, root := range info.Retained {
		fmt.Fprintf(&b, "retained epoch=%d stored=%s ", root.Epoch, printedTime(root.Time))
		if root.Version != 0 {
			fmt.Fprintf(&b, "unreadable=yes version=%d\n", root.Version)
			continue
		}
		fmt.Fprintf(&b, "inodes=%d used-bytes=%d\n", root.File.Inodes, root.File.Bytes)
	}
	return b.String()
}

// printedTime is how the commands print a time of fsinfo, which is in nanoseconds since 1970.
func printedTime(ns int64) string {
	return time.Unix(0, ns).UTC().Format("2006-01-02T15:04:05Z")
}

// runInspectCheck is strata admin check after its flags were judged. It prints one line for
// each finding, as soon as it is reported, and then the verdict. Without a sound start there
// is nothing to give a verdict on, so it prints nothing and returns the error. damaged says
// that damage was found.
//
// Spec: docs/adr/0070-strata-only-mounts-and-strata-admin-describes-and-checks-a-filesystem.md §7, §8
func runInspectCheck(ctx context.Context, ref bucketRef, source bucketFlags, keyFile string, contents bool, memory int64, log *slog.Logger, stdout io.Writer) (damaged bool, err error) {
	f, _, err := openFilesystem(ctx, ref, source, keyFile, log)
	if err != nil {
		return false, err
	}
	options := inspect.CheckOptions{
		Contents: contents,
		Progress: logProgress(log, time.Now),
		Memory:   memory,
	}
	r, err := f.Check(ctx, options, func(found inspect.Finding) error {
		_, err := io.WriteString(stdout, findingLine(found))
		return err
	})
	if r.IsCounted && r.Unreached > 0 {
		log.Warn("objects without a name use space in this filesystem", "count", r.Unreached)
	}
	// The error of Check goes first: it says why the check is not complete.
	if _, werr := io.WriteString(stdout, verdictLine(r, contents, err)); err == nil {
		err = werr
	}
	return r.Damaged(), err
}

// findingLine returns the line for f, with its newline.
//
// Spec: docs/adr/0070-strata-only-mounts-and-strata-admin-describes-and-checks-a-filesystem.md §7
func findingLine(f inspect.Finding) string {
	if f.Kind == inspect.KindPath {
		file := "none"
		if f.Name != "" {
			file = strconv.QuoteToASCII(f.Name)
		}
		return fmt.Sprintf("path inode=%d file=%s\n", f.Inode, file)
	}

	line := fmt.Sprintf("%s epoch=%d", f.Kind, f.Epoch)
	switch f.Kind {
	case inspect.KindMissing, inspect.KindDamaged:
		line += findingPlace(f)
	case inspect.KindMalformed, inspect.KindNewer, inspect.KindUnchecked:
		line += findingPlace(f) + " error=" + strconv.QuoteToASCII(f.Err.Error())
	case inspect.KindRecord:
		line += fmt.Sprintf(" inode=%d error=%s", f.Inode, strconv.QuoteToASCII(f.Err.Error()))
	case inspect.KindEntry:
		line += fmt.Sprintf(" directory=%d name=%s inode=%d reason=%s",
			f.Directory, strconv.QuoteToASCII(f.Name), f.Inode, f.Reason)
		if f.Reason == "free" {
			// The number can be used again, and the name would then lead to another object.
			line += " urgent=yes"
		}
	case inspect.KindLinks:
		line += fmt.Sprintf(" inode=%d record=%d counted=%d", f.Inode, f.Want, f.Got)
	case inspect.KindLoop:
		line += fmt.Sprintf(" inode=%d", f.Inode)
	case inspect.KindTotals:
		line += fmt.Sprintf(" inodes=%d counted-inodes=%d used-bytes=%d counted-bytes=%d",
			f.Totals[0][0], f.Totals[1][0], f.Totals[0][1], f.Totals[1][1])
	}
	return line + "\n"
}

// findingPlace returns the pairs that say where f is, each with a space before it. It is
// empty for a finding that has no place (ADR 0070 §7).
func findingPlace(f inspect.Finding) string {
	var b strings.Builder
	if f.Ref != (block.Ref{}) {
		fmt.Fprintf(&b, " kind=%s block=%s", f.Ref.Kind, f.Ref.Key())
	}
	switch {
	case f.Inode != 0:
		fmt.Fprintf(&b, " inode=%d", f.Inode)
		if f.Length > 0 {
			fmt.Fprintf(&b, " offset=%d length=%d", f.Offset, f.Length)
		}
	case f.Length > 0:
		// A place in the inode file, which the records in it say better than its bytes.
		fmt.Fprintf(&b, " first-inode=%d last-inode=%d", f.Offset/inode.Size, (f.Offset+f.Length-1)/inode.Size)
	}
	return b.String()
}

// verdictLine returns the last line of a check, with its newline. err is what Check
// returned, so complete=yes says that everything was looked at, and not that it is sound.
//
// Spec: docs/adr/0070-strata-only-mounts-and-strata-admin-describes-and-checks-a-filesystem.md §7
func verdictLine(r inspect.Result, contents bool, err error) string {
	verdict := "intact"
	switch commandStatus(r.Damaged(), err) {
	case 3:
		verdict = "damaged"
	case 1:
		verdict = "unknown"
	}
	unreached, paths := "unknown", "some"
	if r.IsCounted {
		unreached = strconv.FormatUint(r.Unreached, 10)
	}
	if r.HasAllPaths {
		paths = "all"
	}

	var b strings.Builder
	fmt.Fprintf(&b, "result=%s complete=%s epoch=%d contents=%s objects=%d chunks=%d",
		verdict, yesNo(err == nil), r.Epoch, yesNo(contents), r.Objects, r.Chunks)
	for _, kind := range []inspect.Kind{
		inspect.KindMissing, inspect.KindDamaged, inspect.KindMalformed, inspect.KindRecord, inspect.KindEntry,
		inspect.KindLinks, inspect.KindLoop, inspect.KindNewer, inspect.KindUnchecked, inspect.KindTotals,
	} {
		fmt.Fprintf(&b, " %s=%d", kind, r.Found[kind])
	}
	fmt.Fprintf(&b, " unreached=%s paths=%s\n", unreached, paths)
	return b.String()
}

// logProgress returns what logs the progress of a check, at most once in each
// progressInterval of the clock now. inspect calls it far more often, and never twice at
// once, so it needs no lock.
//
// Spec: docs/adr/0070-strata-only-mounts-and-strata-admin-describes-and-checks-a-filesystem.md §7
func logProgress(log *slog.Logger, now func() time.Time) func(inspect.Progress) {
	last := now()
	return func(p inspect.Progress) {
		at := now()
		if at.Sub(last) < progressInterval {
			return
		}
		last = at
		log.Info("check is running", "step", string(p.Step), "pass", p.Pass, "done", p.Done, "of", p.Total)
	}
}

// yesNo is how the commands print a bool.
func yesNo(b bool) string {
	if b {
		return "yes"
	}
	return "no"
}
