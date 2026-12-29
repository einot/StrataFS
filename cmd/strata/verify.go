package main

// The command strata admin check: how its findings, its verdict and its progress
// are printed. It reads bucket format 2, for which the rules of ADR 0046 still
// hold.
//
// Spec: docs/adr/0070-strata-only-mounts-and-strata-admin-describes-and-checks-a-filesystem.md §1, §13;
// docs/adr/0046-admin-commands-read-the-bucket-and-never-write-it.md §4, §5

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"strconv"
	"time"

	"strata/internal/blobfs"
	"strata/internal/store"
)

// progressInterval is the least time between two progress records, and before
// the first one.
const progressInterval = 10 * time.Second

// runVerify prints one line for each finding of blobfs.Verify, as soon as it is
// reported, and then the verdict. Without a current namespace there is nothing
// to give a verdict on, so it prints nothing and returns the error. damaged
// says that damage was found.
//
// Spec: docs/adr/0046-admin-commands-read-the-bucket-and-never-write-it.md §4, §5
func runVerify(ctx context.Context, r store.Reader, opts blobfs.VerifyOptions, log *slog.Logger, stdout io.Writer) (damaged bool, err error) {
	last := time.Now()
	opts.Progress = func(step blobfs.VerifyStep, done, total int) {
		if time.Since(last) < progressInterval {
			return
		}
		last = time.Now()
		log.Info("check is running", "step", step, "done", done, "of", total)
	}

	res, err := blobfs.Verify(ctx, r, opts, func(f blobfs.Finding) error {
		_, err := io.WriteString(stdout, findingLine(f))
		return err
	})
	if res.Snapshots == 0 {
		return res.Damaged(), err
	}

	result := "intact"
	switch commandStatus(res.Damaged(), err) {
	case 3:
		result = "damaged"
	case 1:
		result = "unknown"
	}
	_, werr := fmt.Fprintf(stdout, "result=%s complete=%s epoch=%d all=%s contents=%s snapshots=%d chunks=%d "+
		"missing=%d wrong-size=%d corrupt=%d namespace=%d damaged-snapshots=%d unchecked=%d\n",
		result, yesNo(err == nil), res.Epoch, yesNo(opts.All), yesNo(opts.Contents), res.Snapshots, res.Chunks,
		res.Missing, res.WrongSize, res.Corrupt, res.Namespace, res.DamagedSnapshots, res.Unchecked)
	if err == nil {
		err = werr
	}
	return res.Damaged(), err
}

// findingLine returns the line for f, with its newline.
func findingLine(f blobfs.Finding) string {
	head := fmt.Sprintf("%s epoch=%d", f.Kind, f.Epoch)
	switch f.Kind {
	case blobfs.FindingNamespace:
		return fmt.Sprintf("%s error=%s\n", head, strconv.QuoteToASCII(f.Err.Error()))
	case blobfs.FindingSnapshot:
		return fmt.Sprintf("%s key=%s error=%s\n", head, strconv.QuoteToASCII(f.Key), strconv.QuoteToASCII(f.Err.Error()))
	}

	head += fmt.Sprintf(" chunk=%s size=%d", f.Chunk, f.Size)
	switch f.Kind {
	case blobfs.FindingUnchecked:
		return fmt.Sprintf("%s error=%s\n", head, strconv.QuoteToASCII(f.Err.Error()))
	case blobfs.FindingWrongSize:
		head += fmt.Sprintf(" found=%d", f.Found)
	}
	file := "file=" + strconv.QuoteToASCII(f.File)
	if f.File == "" {
		file = fmt.Sprintf("inode=%d", f.Inode)
	}
	return fmt.Sprintf("%s %s offset=%d places=%d\n", head, file, f.Offset, f.Places)
}

// yesNo is how the commands print a bool.
func yesNo(b bool) string {
	if b {
		return "yes"
	}
	return "no"
}
