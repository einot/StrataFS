package main

// The command line. The arguments are read as cmd/strata/flags.go reads them,
// from which this is a copy: that file is in package main and depends on its
// globals, so it cannot be shared.
//
// Spec: docs/strata-measure.md;
// docs/adr/0063-the-block-layer-checks-every-fetch-bounds-what-it-holds-and-decides-every-upload.md §13

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"net/url"
	"strings"
	"unicode/utf8"

	"strata/internal/measure"
)

// helpText is what --help prints.
const helpText = `strata-measure - measure an S3 endpoint for strata's block layer

It runs the probes of docs/strata-measure.md with strata's own S3 client, and
prints a table for each. It writes only under strata-measure/, refuses a
bucket that holds anything else, and deletes nothing. Use a bucket made for
it, and delete the bucket afterwards.

A full run, --probe all, moves about 17 GiB and takes up to about 8 minutes.
With --probe swap, it moves about 103 MiB. On AWS, requests and traffic out
of the region are billed.

Usage:
  strata-measure --bucket s3://BUCKET [flags]

Credentials come from AWS_ACCESS_KEY_ID, AWS_SECRET_ACCESS_KEY and
AWS_SESSION_TOKEN.

Exit status:
  0  every probe ran to the end; a failed request is counted, not fatal
  1  the bucket was refused, the run was interrupted, or it failed
  2  the command line is wrong

Flags:
A long flag takes two dashes and a one-letter flag takes one. Give a value as
--flag VALUE or --flag=VALUE, or as -f VALUE.

  -b, --bucket s3://BUCKET
        the bucket to measure in
  -e, --endpoint URL
        S3 endpoint, as http://HOST[:PORT] or https://HOST[:PORT] (default: AWS for the given region)
  -h, --help
        print this help, then exit
      --path-style
        use path-style S3 addressing (required by MinIO and most S3-compatible servers)
      --probe NAME
        the probe to run: latency, throughput, swap or all (default all). all is latency and throughput
      --region REGION
        S3 region (default us-east-1)
`

// options is what the command line asks for.
type options struct {
	bucket    string // the name, without s3://
	endpoint  string // as given, "" if none was
	region    string
	pathStyle bool
	probes    measure.Probes
}

// probeValue is the flag.Value of --probe.
type probeValue struct{ probes measure.Probes }

func (v *probeValue) String() string {
	switch v.probes {
	case measure.ProbeLatency:
		return "latency"
	case measure.ProbeThroughput:
		return "throughput"
	case measure.ProbeSwap:
		return "swap"
	case measure.ProbeAll:
		return "all"
	}
	return ""
}

func (v *probeValue) Set(s string) error {
	switch s {
	case "latency":
		v.probes = measure.ProbeLatency
	case "throughput":
		v.probes = measure.ProbeThroughput
	case "swap":
		v.probes = measure.ProbeSwap
	case "all":
		v.probes = measure.ProbeAll
	default:
		return errors.New("give latency, throughput, swap or all")
	}
	return nil
}

// parseOptions reads and checks args. It returns flag.ErrHelp if help was asked
// for; any other error is a usage error.
func parseOptions(args []string) (options, error) {
	var o options
	var bucket string
	probe := probeValue{measure.ProbeAll}

	// The usage strings are empty, since helpText holds the whole help.
	fs := flag.NewFlagSet("strata-measure", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.StringVar(&bucket, "bucket", "", "")
	fs.StringVar(&o.endpoint, "endpoint", "", "")
	fs.StringVar(&o.region, "region", "us-east-1", "")
	fs.BoolVar(&o.pathStyle, "path-style", false, "")
	fs.Var(&probe, "probe", "")
	fs.Bool("help", false, "")
	if err := parseFlags(fs, args); err != nil {
		return options{}, err
	}
	o.probes = probe.probes

	// No flag takes an empty value, so an empty one was not given.
	if bucket == "" {
		return options{}, errors.New("--bucket is required")
	}
	name, ok := strings.CutPrefix(bucket, "s3://")
	switch {
	case !ok:
		return options{}, fmt.Errorf("--bucket %q is not s3://BUCKET: strata-measure measures an S3 endpoint", bucket)
	case name == "":
		return options{}, fmt.Errorf("--bucket %q has no bucket name", bucket)
	case strings.Contains(name, "/"):
		return options{}, fmt.Errorf("--bucket %q names something after the bucket: give s3://BUCKET alone", bucket)
	}
	o.bucket = name

	if o.endpoint != "" {
		if err := vetEndpoint(o.endpoint); err != nil {
			return options{}, err
		}
	}
	return o, nil
}

// vetEndpoint refuses an endpoint that is not a scheme and a host. No text of
// it repeats the value, which can hold a password or a signed query.
func vetEndpoint(endpoint string) error {
	// Before url.Parse, whose error would come first and quotes the value.
	if strings.Contains(endpoint, "@") {
		return errors.New(`--endpoint holds "@": strata-measure takes no user name or password in the URL, only credentials in the environment`)
	}
	u, err := url.Parse(endpoint)
	if err != nil ||
		(u.Scheme != "http" && u.Scheme != "https") ||
		u.Opaque != "" || u.Host == "" ||
		(u.Path != "" && u.Path != "/") ||
		strings.ContainsAny(endpoint, "?#") {
		return errors.New("--endpoint is not of the form http://HOST[:PORT] or https://HOST[:PORT]")
	}
	return nil
}

// flagLetters gives each one-letter flag its long name.
var flagLetters = map[byte]string{
	'b': "bucket",
	'e': "endpoint",
	'h': "help",
}

// parseFlags reads args into fs. It returns nil, flag.ErrHelp when help was asked
// for, or a usage error. It prints nothing.
//
// The arguments are read from left to right and the first fault is the one
// reported.
func parseFlags(fs *flag.FlagSet, args []string) error {
	for len(args) > 0 {
		arg := args[0]
		args = args[1:]

		var err error
		switch {
		case arg == "--":
			if len(args) == 0 {
				return nil
			}
			return strayArgument(fs, args[0])
		case len(arg) < 2 || arg[0] != '-':
			return strayArgument(fs, arg)
		case arg[1] == '-':
			args, err = parseLong(fs, arg, args)
		default:
			args, err = parseLetters(fs, arg, args)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// strayArgument refuses arg, which is not a flag.
func strayArgument(fs *flag.FlagSet, arg string) error {
	return fmt.Errorf("unexpected argument %q: %s takes only flags", arg, fs.Name())
}

// parseLong reads arg, which begins with two dashes, and returns what is left
// of rest, the arguments after it.
func parseLong(fs *flag.FlagSet, arg string, rest []string) ([]string, error) {
	name, value, hasValue := strings.Cut(arg[2:], "=")
	f := fs.Lookup(name)
	if f == nil {
		if len(name) == 1 && letterFlag(fs, rune(name[0])) != nil {
			return nil, fmt.Errorf("unknown flag --%s; did you mean -%s?", name, name)
		}
		return nil, fmt.Errorf("unknown flag %q", "--"+name)
	}

	given := "--" + name
	if !hasValue {
		if isBoolFlag(f) {
			value = "true"
		} else {
			var err error
			if value, rest, err = nextValue(f, given, rest); err != nil {
				return nil, err
			}
		}
	}
	return rest, setFlag(fs, f, given, value)
}

// parseLetters reads arg, which begins with one dash and is longer than that,
// and returns what is left of rest, the arguments after it.
func parseLetters(fs *flag.FlagSet, arg string, rest []string) ([]string, error) {
	letters := arg[1:]

	// Before any letter is read, so that a long flag given with one dash is
	// named as such, whatever letters it begins with.
	if name, _, _ := strings.Cut(letters, "="); fs.Lookup(name) != nil {
		return nil, fmt.Errorf("unknown flag -%s; did you mean --%s?", name, name)
	}

	for i, c := range letters {
		f := letterFlag(fs, c)
		if f == nil {
			if utf8.RuneCountInString(letters) == 1 {
				return nil, fmt.Errorf("unknown flag %q", arg)
			}
			return nil, fmt.Errorf("unknown flag %q: a long flag takes two dashes", arg)
		}

		given := "-" + string(c)
		value := "true"
		if !isBoolFlag(f) {
			// A known letter is one byte long.
			if i != len(letters)-1 {
				return nil, fmt.Errorf("unknown flag %q: %s takes its value as the next argument, and a long flag takes two dashes", arg, given)
			}
			var err error
			if value, rest, err = nextValue(f, given, rest); err != nil {
				return nil, err
			}
		}
		if err := setFlag(fs, f, given, value); err != nil {
			return nil, err
		}
	}
	return rest, nil
}

// letterFlag returns the flag of fs that the letter c stands for, or nil.
func letterFlag(fs *flag.FlagSet, c rune) *flag.Flag {
	// Checked before the conversion, which would turn a rune outside ASCII
	// into some other letter.
	if c >= utf8.RuneSelf {
		return nil
	}
	name, ok := flagLetters[byte(c)]
	if !ok {
		return nil
	}
	return fs.Lookup(name)
}

// isBoolFlag says whether f is a boolean, as the flag package decides it.
func isBoolFlag(f *flag.Flag) bool {
	b, ok := f.Value.(interface{ IsBoolFlag() bool })
	return ok && b.IsBoolFlag()
}

// nextValue takes f's value from the front of rest. given is the flag as the
// command line spells it.
//
// An argument that looks like a flag is refused, so that a forgotten value
// does not swallow the flag after it. A negative number does not look like one.
func nextValue(f *flag.Flag, given string, rest []string) (string, []string, error) {
	if len(rest) == 0 {
		return "", nil, fmt.Errorf("%s needs a value", given)
	}
	value := rest[0]
	if len(value) > 1 && value[0] == '-' && (value[1] < '0' || value[1] > '9') {
		return "", nil, fmt.Errorf("%s needs a value, but the next argument is %q: write --%s=VALUE for a value that begins with -", given, value, f.Name)
	}
	return value, rest[1:], nil
}

// setFlag sets f, and returns flag.ErrHelp if that asked for help. given is
// the flag as the command line spells it.
func setFlag(fs *flag.FlagSet, f *flag.Flag, given, value string) error {
	if value == "" {
		return fmt.Errorf("%s has an empty value", given)
	}
	if err := fs.Set(f.Name, value); err != nil {
		return fmt.Errorf("invalid value %q for %s: %w", value, given, err)
	}
	if f.Name == "help" && f.Value.String() == "true" {
		return flag.ErrHelp
	}
	return nil
}
