// Command strata-measure measures an S3 endpoint for strata's block layer.
//
// Spec: docs/strata-measure.md;
// docs/adr/0063-the-block-layer-checks-every-fetch-bounds-what-it-holds-and-decides-every-upload.md §13
package main

import (
	"context"
	"crypto/rand"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"runtime"
	"runtime/debug"
	"strconv"
	"strings"
	"syscall"
	"time"

	"strata/internal/measure"
	"strata/internal/store"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	code := run(ctx, os.Args[1:], os.Getenv, os.Stdout, os.Stderr, openS3, measure.DefaultPlan())
	stop()
	os.Exit(code)
}

// run runs strata-measure with args, which leave out the program's name, and returns the
// exit status. main calls it with signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM),
// os.Getenv, os.Stdout, os.Stderr, an open that calls store.NewS3 (returning a nil
// interface on error), and measure.DefaultPlan().
func run(ctx context.Context, args []string, getenv func(string) string, stdout, stderr io.Writer,
	open func(store.S3Config) (measure.Store, error), plan measure.Plan) int {
	fail := func(err error) int {
		fmt.Fprintf(stderr, "strata-measure: %s\n", measure.Escape(err.Error()))
		return 1
	}

	o, err := parseOptions(args)
	if errors.Is(err, flag.ErrHelp) {
		if _, err := io.WriteString(stdout, helpText); err != nil {
			return fail(err)
		}
		return 0
	}
	if err != nil {
		fmt.Fprintf(stderr, "strata-measure: %s\nRun \"strata-measure --help\" to list the flags.\n", measure.Escape(err.Error()))
		return 2
	}

	creds := store.Credentials{
		AccessKeyID:     getenv("AWS_ACCESS_KEY_ID"),
		SecretAccessKey: getenv("AWS_SECRET_ACCESS_KEY"),
		SessionToken:    getenv("AWS_SESSION_TOKEN"),
	}
	if creds.AccessKeyID == "" || creds.SecretAccessKey == "" {
		return fail(errors.New("AWS_ACCESS_KEY_ID and AWS_SECRET_ACCESS_KEY must be set"))
	}
	st, err := open(store.S3Config{
		Endpoint:  o.endpoint,
		Bucket:    o.bucket,
		Region:    o.region,
		Creds:     creds,
		PathStyle: o.pathStyle,
	})
	if err != nil {
		return fail(err)
	}
	earlier, err := measure.CheckBucket(ctx, st)
	if err != nil {
		return fail(err)
	}
	prefix, err := measure.NewRunPrefix(time.Now(), rand.Reader)
	if err != nil {
		return fail(err)
	}

	if err := writeHeader(stdout, prefix, o, earlier); err != nil {
		return fail(err)
	}
	start := time.Now()
	_, err = measure.Run(ctx, measure.Config{
		Store:  st,
		Out:    stdout,
		Prefix: prefix,
		Plan:   plan,
		Probes: o.probes,
	})
	// Before err: an interrupted run gets this text, whether Run returned ctx's error,
	// a writer's error or nil.
	if ctx.Err() != nil {
		return fail(errors.New("interrupted: the objects written so far stay in the bucket"))
	}
	if err != nil {
		return fail(err)
	}
	if _, err := fmt.Fprintf(stdout, "\ndone in %s\n", time.Since(start).Round(time.Second)); err != nil {
		return fail(err)
	}
	return 0
}

// openS3 opens strata's S3 client. It returns a nil interface on error, not a typed nil.
func openS3(cfg store.S3Config) (measure.Store, error) {
	s, err := store.NewS3(cfg)
	if err != nil {
		return nil, err
	}
	return s, nil
}

// writeHeader writes the lines that name the run, the store and the build.
func writeHeader(w io.Writer, prefix string, o options, earlier bool) error {
	id := strings.TrimSuffix(strings.TrimPrefix(prefix, measure.RootPrefix), "/")
	if _, err := fmt.Fprintf(w, "strata-measure: run %s\n", id); err != nil {
		return err
	}
	if _, err := fmt.Fprintf(w, "bucket=%s endpoint=%s region=%s path-style=%t\n",
		strconv.QuoteToASCII(o.bucket), strconv.QuoteToASCII(o.endpoint), strconv.QuoteToASCII(o.region), o.pathStyle); err != nil {
		return err
	}
	if _, err := fmt.Fprintf(w, "go=%s os=%s/%s cpus=%d commit=%s\n",
		runtime.Version(), runtime.GOOS, runtime.GOARCH, runtime.GOMAXPROCS(0), commit()); err != nil {
		return err
	}
	if !earlier {
		return nil
	}
	_, err := io.WriteString(w, "note: the bucket holds objects of earlier runs; they stay\n")
	return err
}

// commit names the commit that this binary was built from.
func commit() string {
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return "unknown"
	}
	revision, modified := "", ""
	for _, s := range info.Settings {
		switch {
		case s.Key == "vcs.revision":
			revision = s.Value
		case s.Key == "vcs.modified" && s.Value == "true":
			modified = "+modified"
		}
	}
	if revision == "" {
		return "unknown"
	}
	return revision + modified
}
