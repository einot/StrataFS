// Command strata-measure measures an S3 endpoint for strata's block layer.
//
// Spec: docs/strata-measure.md;
// docs/adr/0063-the-block-layer-checks-every-fetch-bounds-what-it-holds-and-decides-every-upload.md §13
package main

import (
	"context"
	"io"
	"os"
	"os/signal"
	"syscall"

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
	return 1
}

// openS3 opens strata's S3 client. It returns a nil interface on error, not a typed nil.
func openS3(cfg store.S3Config) (measure.Store, error) {
	s, err := store.NewS3(cfg)
	if err != nil {
		return nil, err
	}
	return s, nil
}
