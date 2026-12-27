package main

// Tests of the command line: docs/strata-measure.md §3 and §9.

import (
	"fmt"
	"strings"
	"testing"
)

// The help text of §9.
const wantHelp = `strata-measure - measure an S3 endpoint for strata's block layer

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

// §3.2 and §3.3: every row of the table of texts.
func TestUsageErrors(t *testing.T) {
	const (
		letterValue = `: -b takes its value as the next argument, and a long flag takes two dashes`
		twoDashes   = `: a long flag takes two dashes`
		dashValue   = `: write --bucket=VALUE for a value that begins with -`
		onlyFlags   = `: strata-measure takes only flags`
	)
	for _, tc := range []struct {
		args []string
		text string
	}{
		// One dash, long name.
		{[]string{"-bucket", "X"}, `unknown flag -bucket; did you mean --bucket?`},
		{[]string{"-bucket=X"}, `unknown flag -bucket; did you mean --bucket?`},
		{[]string{"-path-style"}, `unknown flag -path-style; did you mean --path-style?`},
		// Two dashes, a letter.
		{[]string{"--b", "X"}, `unknown flag --b; did you mean -b?`},
		{[]string{"--b=X"}, `unknown flag --b; did you mean -b?`},
		{[]string{"--h"}, `unknown flag --h; did you mean -h?`},
		// Unknown long flag.
		{[]string{"--foo=SENTINEL"}, `unknown flag "--foo"`},
		{[]string{"--=x"}, `unknown flag "--"`},
		{[]string{"---bucket"}, `unknown flag "---bucket"`},
		// Unknown letter.
		{[]string{"-x"}, `unknown flag "-x"`},
		{[]string{"-r"}, `unknown flag "-r"`},
		{[]string{"-="}, `unknown flag "-="`},
		{[]string{"-\u0162"}, `unknown flag "-\u0162"`},
		// Several characters, and one of them is not a letter flag.
		{[]string{"-foo"}, `unknown flag "-foo"` + twoDashes},
		{[]string{"-xh"}, `unknown flag "-xh"` + twoDashes},
		// A letter with its value in the same argument.
		{[]string{"-bX"}, `unknown flag "-bX"` + letterValue},
		{[]string{"-b=X"}, `unknown flag "-b=X"` + letterValue},
		{[]string{"-buckt"}, `unknown flag "-buckt"` + letterValue},
		{[]string{"-bh"}, `unknown flag "-bh"` + letterValue},
		// No value.
		{[]string{"--bucket"}, `--bucket needs a value`},
		{[]string{"-b"}, `-b needs a value`},
		// The next argument begins with a dash.
		{[]string{"--bucket", "--probe"}, `--bucket needs a value, but the next argument is "--probe"` + dashValue},
		{[]string{"-b", "-e"}, `-b needs a value, but the next argument is "-e"` + dashValue},
		// Empty value.
		{[]string{"--region", ""}, `--region has an empty value`},
		{[]string{"--region="}, `--region has an empty value`},
		{[]string{"-b", ""}, `-b has an empty value`},
		{[]string{"-e", ""}, `-e has an empty value`},
		{[]string{"--path-style="}, `--path-style has an empty value`},
		// A value of the wrong kind.
		{[]string{"--path-style=x"}, `invalid value "x" for --path-style: parse error`},
		{[]string{"--help=x"}, `invalid value "x" for --help: parse error`},
		{[]string{"--probe", "x"}, `invalid value "x" for --probe: give latency, throughput, swap or all`},
		// Not a flag.
		{[]string{"x"}, `unexpected argument "x"` + onlyFlags},
		{[]string{"-"}, `unexpected argument "-"` + onlyFlags},
		{[]string{""}, `unexpected argument ""` + onlyFlags},
		{[]string{"--bucket", "s3://b", "--", "x"}, `unexpected argument "x"` + onlyFlags},
		// The first fault is the one reported, also before the help.
		{[]string{"x", "--help"}, `unexpected argument "x"` + onlyFlags},
		{[]string{"--foo", "--region="}, `unknown flag "--foo"`},
	} {
		t.Run(fmt.Sprintf("%q", tc.args), func(t *testing.T) {
			res := testRun{args: tc.args}.do(t)
			checkUsage(t, res, tc.text)
			if strings.Contains(res.stdout+res.stderr, "SENTINEL") {
				t.Errorf("the value of an unknown flag is repeated: %q", res.stderr)
			}
		})
	}
}

// §3.2: the forms that are accepted, seen in what open receives.
func TestAcceptedArguments(t *testing.T) {
	const latency, throughput, swap = "\nlatency: ", "\nthroughput: ", "\nswap: "
	for _, tc := range []struct {
		args       []string
		region     string
		pathStyle  bool
		latency    bool
		throughput bool
		swap       bool
	}{
		{[]string{"--bucket=s3://b"}, "us-east-1", false, true, true, false},
		{[]string{"--bucket", "s3://b"}, "us-east-1", false, true, true, false},
		{[]string{"-b", "s3://b"}, "us-east-1", false, true, true, false},
		{[]string{"-b", "s3://a", "--bucket=s3://b"}, "us-east-1", false, true, true, false},
		{[]string{"-b", "s3://b", "--"}, "us-east-1", false, true, true, false},
		{[]string{"--help=false", "--bucket", "s3://b"}, "us-east-1", false, true, true, false},
		{[]string{"-b", "s3://b", "--path-style"}, "us-east-1", true, true, true, false},
		{[]string{"-b", "s3://b", "--path-style", "--path-style=false"}, "us-east-1", false, true, true, false},
		{[]string{"-b", "s3://b", "--region", "eu-north-1"}, "eu-north-1", false, true, true, false},
		{[]string{"-b", "s3://b", "--region", "-1"}, "-1", false, true, true, false},
		{[]string{"-b", "s3://b", "--region", "-"}, "-", false, true, true, false},
		{[]string{"-b", "s3://b", "--region=-odd"}, "-odd", false, true, true, false},
		{[]string{"-b", "s3://b", "--region=a=b"}, "a=b", false, true, true, false},
		{[]string{"-b", "s3://b", "--probe", "all"}, "us-east-1", false, true, true, false},
		{[]string{"-b", "s3://b", "--probe", "latency"}, "us-east-1", false, true, false, false},
		{[]string{"-b", "s3://b", "--probe=throughput"}, "us-east-1", false, false, true, false},
		{[]string{"-b", "s3://b", "--probe", "latency", "--probe", "throughput"}, "us-east-1", false, false, true, false},
		{[]string{"-b", "s3://b", "--probe", "throughput", "--probe", "latency"}, "us-east-1", false, true, false, false},
		{[]string{"-b", "s3://b", "--probe", "swap"}, "us-east-1", false, false, false, true},
		{[]string{"-b", "s3://b", "--probe=swap"}, "us-east-1", false, false, false, true},
		{[]string{"-b", "s3://b", "--probe", "all", "--probe", "swap"}, "us-east-1", false, false, false, true},
		{[]string{"-b", "s3://b", "--probe", "swap", "--probe", "all"}, "us-east-1", false, true, true, false},
	} {
		t.Run(fmt.Sprintf("%q", tc.args), func(t *testing.T) {
			res := testRun{args: tc.args}.do(t)
			cfg := checkRan(t, res)
			if cfg.Bucket != "b" || cfg.Region != tc.region || cfg.PathStyle != tc.pathStyle {
				t.Errorf("open got bucket %q, region %q, path style %t; want b, %q, %t",
					cfg.Bucket, cfg.Region, cfg.PathStyle, tc.region, tc.pathStyle)
			}
			if got := strings.Contains(res.stdout, latency); got != tc.latency {
				t.Errorf("latency header: %t, want %t", got, tc.latency)
			}
			if got := strings.Contains(res.stdout, throughput); got != tc.throughput {
				t.Errorf("throughput header: %t, want %t", got, tc.throughput)
			}
			if got := strings.Contains(res.stdout, swap); got != tc.swap {
				t.Errorf("swap header: %t, want %t", got, tc.swap)
			}
			if got := len(res.store.keys("PutIfMatch")) > 0; got != tc.swap {
				t.Errorf("a conditional PUT was made: %t, want %t", got, tc.swap)
			}
		})
	}
}

// §3.2: an on or off flag takes every spelling of strconv.ParseBool.
func TestPathStyleSpellings(t *testing.T) {
	for _, tc := range []struct {
		want  bool
		words string
	}{
		{true, "1 t T TRUE true True"},
		{false, "0 f F FALSE false False"},
	} {
		for _, word := range strings.Fields(tc.words) {
			t.Run(word, func(t *testing.T) {
				res := testRun{args: []string{"-b", "s3://b", "--probe=latency", "--path-style=" + word}}.do(t)
				if got := checkRan(t, res).PathStyle; got != tc.want {
					t.Errorf("PathStyle = %t, want %t", got, tc.want)
				}
			})
		}
	}
}

// §3.2 and §9: the help.
func TestHelp(t *testing.T) {
	for _, args := range [][]string{
		{"--help"},
		{"-h"},
		{"--help=true"},
		{"-hx"},
		{"-hb=X"},
		{"-h=false"},
		{"--bucket", "s3://b", "--help", "x"},
		{"--bucket", "/tmp/x", "-h", "--foo"},
	} {
		t.Run(fmt.Sprintf("%q", args), func(t *testing.T) {
			res := testRun{args: args}.do(t)
			if res.status != 0 || res.stderr != "" {
				t.Errorf("status %d, standard error %q; want 0 and nothing", res.status, res.stderr)
			}
			if res.stdout != wantHelp {
				t.Errorf("standard output is\n%s\nwant\n%s", res.stdout, wantHelp)
			}
			if len(res.opened) != 0 {
				t.Errorf("open was called with %+v", res.opened)
			}
		})
	}
}

// §3.4: the checks of the bucket, which come before those of the endpoint.
func TestBucketChecks(t *testing.T) {
	const missing = "--bucket is required"
	for _, tc := range []struct {
		args []string
		text string
	}{
		{nil, missing},
		{[]string{"--"}, missing},
		{[]string{"--endpoint", "https://u@h"}, missing},
		{[]string{"--bucket", "/tmp/x"},
			`--bucket "/tmp/x" is not s3://BUCKET: strata-measure measures an S3 endpoint`},
		{[]string{"--bucket", "s3://"}, `--bucket "s3://" has no bucket name`},
		{[]string{"--bucket", "s3://x/y"},
			`--bucket "s3://x/y" names something after the bucket: give s3://BUCKET alone`},
		{[]string{"--endpoint", "https://u@h", "--bucket", "s3://x/"},
			`--bucket "s3://x/" names something after the bucket: give s3://BUCKET alone`},
	} {
		t.Run(fmt.Sprintf("%q", tc.args), func(t *testing.T) {
			checkUsage(t, testRun{args: tc.args}.do(t), tc.text)
		})
	}
}

// §3.4 and §5: the endpoints that are refused, by texts that do not repeat them.
func TestEndpointRefused(t *testing.T) {
	const (
		at   = `--endpoint holds "@": strata-measure takes no user name or password in the URL, only credentials in the environment`
		form = `--endpoint is not of the form http://HOST[:PORT] or https://HOST[:PORT]`
	)
	for _, tc := range []struct{ value, text string }{
		{"https://SUSER:SPASS@host", at},
		{"https://u:SPASS@[bad", at},
		{"https://host?X-Amz-Credential=SENT", form},
		{"https://host#SENT", form},
		{"https://host?", form},
		{"https://host#", form},
		{"https://[bad", form},
		{"ftp://host", form},
		{"host:9000", form},
		{"https://", form},
		{"https://host/path", form},
	} {
		for _, args := range [][]string{
			{"--endpoint", tc.value},
			{"--endpoint=" + tc.value},
			{"-e", tc.value},
		} {
			t.Run(fmt.Sprintf("%q", args), func(t *testing.T) {
				res := testRun{args: append([]string{"--bucket", "s3://b"}, args...)}.do(t)
				checkUsage(t, res, tc.text)
				for _, sentinel := range []string{"SUSER", "SPASS", "SENT", "X-Amz"} {
					if strings.Contains(res.stdout+res.stderr, sentinel) {
						t.Errorf("the output holds %s: %q", sentinel, res.stdout+res.stderr)
					}
				}
			})
		}
	}
}

// §3.4, §4 and §8.1: the endpoints that are accepted reach open and the header as given.
func TestEndpointAccepted(t *testing.T) {
	for _, value := range []string{"http://127.0.0.1:9000", "https://host/", "https://host"} {
		for _, args := range [][]string{
			{"--endpoint", value},
			{"--endpoint=" + value},
			{"-e", value},
		} {
			t.Run(fmt.Sprintf("%q", args), func(t *testing.T) {
				res := testRun{args: append([]string{"-b", "s3://b", "--probe=latency"}, args...)}.do(t)
				if got := checkRan(t, res).Endpoint; got != value {
					t.Errorf("open got endpoint %q, want %q", got, value)
				}
				if want := ` endpoint="` + value + `" `; !strings.Contains(res.stdout, want) {
					t.Errorf("the header lacks %q:\n%s", want, res.stdout)
				}
			})
		}
	}
}
