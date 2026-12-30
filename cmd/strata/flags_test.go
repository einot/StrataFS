package main

// Clean-room tests for how strata reads its command line, issue #217, written
// without reading the implementation, from
// docs/adr/0049-a-long-flag-takes-two-dashes-and-a-one-letter-flag-takes-one.md:
// sections 1 to 3 (parseFlags), section 4 (the exit status and the streams),
// section 5 (writeFlags and the help), section 6 (the signatures) and section
// 7 (the test surface). --check left the mount with part K8 of ADR 0070, and what
// it gives now is in admin_command_test.go. The flags of the mount, and those that
// left it, are of
// docs/adr/0069-the-new-backend-answers-each-call-from-one-view-and-a-read-waits-while-the-store-is-away.md
// section 17.
//
// A runMain test must never be able to serve, because that would hang. Every
// command line that a wrong parser could take for a mount therefore carries
// --version, or names a missing directory or none, and every call has a bound. No
// mount makes a directory (ADR 0069 section 16).

import (
	"bytes"
	"errors"
	"flag"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"
)

// flags49Bound is how long a test waits for runMain before it reports it as
// hung.
const flags49Bound = 30 * time.Second

// flags49Hint is the second line after a refused command line (ADR 0049
// section 4).
const flags49Hint = "Run \"strata --help\" to list the flags.\n"

// flags49Values holds the values of flags49Set's flags.
type flags49Values struct {
	bucket            string
	endpoint          string
	listen            string
	readOnly          bool
	verbose           bool
	version           bool
	help              bool
	verifyChunks      bool
	chunkSize         int
	snapshotRetention int
	commitInterval    time.Duration
}

// flags49Defaults returns the values of flags49Set before anything is parsed.
func flags49Defaults() flags49Values {
	return flags49Values{
		listen:            "127.0.0.1:12049",
		verifyChunks:      true,
		chunkSize:         1024,
		snapshotRetention: 64,
		commitInterval:    5 * time.Second,
	}
}

// flags49Set makes a fresh FlagSet with some long flags, and the values that it
// sets. chunk-size, snapshot-retention and verify-chunks are no flags of the mount
// any more, but a set that defines one keeps it (ADR 0069 section 17).
func flags49Set() (*flag.FlagSet, *flags49Values) {
	d := flags49Defaults()
	v := &flags49Values{}
	set := flag.NewFlagSet("strata", flag.ContinueOnError)
	set.StringVar(&v.bucket, "bucket", d.bucket, "`BUCKET` holding the filesystem")
	set.StringVar(&v.endpoint, "endpoint", d.endpoint, "S3 endpoint `URL`")
	set.StringVar(&v.listen, "listen", d.listen, "`ADDRESS` to serve on")
	set.BoolVar(&v.readOnly, "read-only", d.readOnly, "refuse every write")
	set.BoolVar(&v.verbose, "verbose", d.verbose, "log more")
	set.BoolVar(&v.version, "version", d.version, "print the build")
	set.BoolVar(&v.help, "help", d.help, "print the help")
	set.BoolVar(&v.verifyChunks, "verify-chunks", d.verifyChunks, "check each chunk")
	set.IntVar(&v.chunkSize, "chunk-size", d.chunkSize, "chunk size in `KiB`")
	set.IntVar(&v.snapshotRetention, "snapshot-retention", d.snapshotRetention, "snapshots to keep")
	set.DurationVar(&v.commitInterval, "commit-interval", d.commitInterval, "time between commits")
	return set, v
}

// flags49Parse runs parseFlags(set, args), and fails the test if it writes to
// the set's output or calls its Usage: parseFlags "prints nothing" (ADR 0049
// section 6).
func flags49Parse(t *testing.T, set *flag.FlagSet, args []string) error {
	t.Helper()
	var out bytes.Buffer
	usage := false
	set.SetOutput(&out)
	set.Usage = func() { usage = true }
	err := parseFlags(set, args)
	if out.Len() != 0 {
		t.Errorf("parseFlags(%q) printed %q, want nothing (ADR 0049 section 6)", args, out.String())
	}
	if usage {
		t.Errorf("parseFlags(%q) called the FlagSet's Usage, want nothing printed (ADR 0049 section 6)", args)
	}
	return err
}

// flags49WantRefusal requires err to be a usageError with exactly the text
// want.
func flags49WantRefusal(t *testing.T, args []string, err error, want string) {
	t.Helper()
	if err == nil {
		t.Errorf("parseFlags(%q) = nil, want the error %q (ADR 0049 section 3)", args, want)
		return
	}
	if err.Error() != want {
		t.Errorf("parseFlags(%q) error\n  got  %s\n  want %s\n(ADR 0049 section 3)", args, err.Error(), want)
	}
	var ue usageError
	if !errors.As(err, &ue) {
		t.Errorf("parseFlags(%q) error %q is a %T, want errors.As to find a usageError (ADR 0049 section 6)", args, err.Error(), err)
	}
}

// TestUsageError pins ADR 0049 section 6: Error is "the text of err", and
// Unwrap gives err.
func TestUsageError(t *testing.T) {
	inner := errors.New("--bucket is required")
	ue := usageError{err: inner}
	if got := ue.Error(); got != inner.Error() {
		t.Errorf("usageError.Error() = %q, want %q (ADR 0049 section 6)", got, inner.Error())
	}
	if got := ue.Unwrap(); got != inner {
		t.Errorf("usageError.Unwrap() = %v, want the error it was made with (ADR 0049 section 6)", got)
	}
}

// TestParseFlagsAccepts pins the command lines that ADR 0049 section 1
// accepts, with every value after them.
func TestParseFlagsAccepts(t *testing.T) {
	cases := []struct {
		args []string
		set  func(v *flags49Values) // what the arguments change
		why  string
	}{
		{nil, func(v *flags49Values) {}, "no arguments change nothing"},
		{[]string{"--bucket", "X"}, func(v *flags49Values) { v.bucket = "X" }, "a value is the next argument"},
		{[]string{"--bucket=X"}, func(v *flags49Values) { v.bucket = "X" }, "a long flag's value may follow ="},
		{[]string{"-b", "X"}, func(v *flags49Values) { v.bucket = "X" }, "a letter's value is the next argument"},
		{[]string{"-e", "X"}, func(v *flags49Values) { v.endpoint = "X" }, "-e is --endpoint"},
		{[]string{"-l", "X"}, func(v *flags49Values) { v.listen = "X" }, "-l is --listen"},
		{[]string{"--bucket=a=b"}, func(v *flags49Values) { v.bucket = "a=b" }, "the first = ends the name"},
		{[]string{"--bucket", "a=b"}, func(v *flags49Values) { v.bucket = "a=b" }, "a next argument is taken whole"},
		{[]string{"--bucket=-odd"}, func(v *flags49Values) { v.bucket = "-odd" }, "a value that begins with - is taken after ="},
		{[]string{"--bucket=--read-only"}, func(v *flags49Values) { v.bucket = "--read-only" }, "a value that looks like a flag is taken after ="},
		{[]string{"--bucket", "-"}, func(v *flags49Values) { v.bucket = "-" }, "- alone is taken as a value"},
		{[]string{"-b", "-"}, func(v *flags49Values) { v.bucket = "-" }, "- alone is taken as a letter's value"},
		{[]string{"--snapshot-retention", "-1"}, func(v *flags49Values) { v.snapshotRetention = -1 }, "a digit follows the dash"},
		{[]string{"--snapshot-retention=-1"}, func(v *flags49Values) { v.snapshotRetention = -1 }, "a negative number after ="},
		{[]string{"--commit-interval", "-5s"}, func(v *flags49Values) { v.commitInterval = -5 * time.Second }, "a digit follows the dash"},
		{[]string{"--chunk-size", "4"}, func(v *flags49Values) { v.chunkSize = 4 }, "an int"},
		{[]string{"--read-only"}, func(v *flags49Values) { v.readOnly = true }, "a flag that is on or off needs no value"},
		{[]string{"-r"}, func(v *flags49Values) { v.readOnly = true }, "-r is --read-only"},
		{[]string{"--read-only=true"}, func(v *flags49Values) { v.readOnly = true }, "a boolean may be given after ="},
		{[]string{"--read-only=1"}, func(v *flags49Values) { v.readOnly = true }, "Go's other spellings still work after ="},
		{[]string{"--verify-chunks=false"}, func(v *flags49Values) { v.verifyChunks = false }, "=false turns a flag off"},
		{[]string{"--verify-chunks=0"}, func(v *flags49Values) { v.verifyChunks = false }, "0 still works after ="},
		{[]string{"--verify-chunks=F"}, func(v *flags49Values) { v.verifyChunks = false }, "F still works after ="},
		{[]string{"-v"}, func(v *flags49Values) { v.verbose = true }, "-v is --verbose"},
		{[]string{"-V"}, func(v *flags49Values) { v.version = true }, "-V is --version"},
		{[]string{"-rv"}, func(v *flags49Values) { v.readOnly, v.verbose = true, true }, "letters can be joined"},
		{[]string{"-vr"}, func(v *flags49Values) { v.readOnly, v.verbose = true, true }, "letters can be joined in any order"},
		{[]string{"-rb", "X"}, func(v *flags49Values) { v.readOnly, v.bucket = true, "X" }, "the last joined letter may take a value"},
		{[]string{"--bucket", "A", "--bucket", "B"}, func(v *flags49Values) { v.bucket = "B" }, "the last value counts"},
		{[]string{"-b", "A", "--bucket", "B"}, func(v *flags49Values) { v.bucket = "B" }, "the last value counts, letter first"},
		{[]string{"--bucket", "A", "-b", "B"}, func(v *flags49Values) { v.bucket = "B" }, "the last value counts, letter last"},
		{[]string{"--read-only", "--read-only=false"}, func(v *flags49Values) {}, "the last value of a boolean counts"},
		{[]string{"--help=false"}, func(v *flags49Values) {}, "--help=false asks for no help (section 4)"},
		{[]string{"--help=false", "-r"}, func(v *flags49Values) { v.readOnly = true }, "strata reads on after --help=false (section 4)"},
		{[]string{"--"}, func(v *flags49Values) {}, "-- alone ends the flags"},
		{[]string{"-r", "--bucket", "X", "--"}, func(v *flags49Values) { v.readOnly, v.bucket = true, "X" }, "-- may be the last argument"},
	}
	for _, tc := range cases {
		set, got := flags49Set()
		if err := flags49Parse(t, set, tc.args); err != nil {
			t.Errorf("parseFlags(%q) error %q, want nil: %s (ADR 0049 section 1)", tc.args, err.Error(), tc.why)
			continue
		}
		want := flags49Defaults()
		tc.set(&want)
		if *got != want {
			t.Errorf("parseFlags(%q) set\n  got  %+v\n  want %+v\n%s (ADR 0049 sections 1 and 2)", tc.args, *got, want, tc.why)
		}
	}
}

// TestParseFlagsHelp pins ADR 0049 section 4: --help acts as soon as it is
// read, so nothing after it is looked at, and the letter h does the same among
// joined letters. A fault before it is in TestParseFlagsRefuses.
func TestParseFlagsHelp(t *testing.T) {
	for _, args := range [][]string{
		{"--help"},
		{"-h"},
		{"-rh"},
		{"-hx"},
		{"-h=false"},
		{"-hb=X"},
		{"--help", "--foo"},
		{"-h", "--foo"},
		{"-rh", "--foo"},
		{"--read-only", "--help", "x"},
	} {
		set, _ := flags49Set()
		err := flags49Parse(t, set, args)
		if !errors.Is(err, flag.ErrHelp) {
			t.Errorf("parseFlags(%q) = %v, want flag.ErrHelp (ADR 0049 sections 4 and 6)", args, err)
		}
		var ue usageError
		if errors.As(err, &ue) {
			t.Errorf("parseFlags(%q) = the usageError %q, want flag.ErrHelp alone: to ask for help is no fault (ADR 0049 section 6)", args, ue.Error())
		}
	}
}

// TestParseFlagsRefusesTheOneDashForm pins the first row of ADR 0049 section
// 3's table for every long flag of the set, with and without a value after =.
// The long name is looked for before any letter, and is printed without its
// value.
func TestParseFlagsRefusesTheOneDashForm(t *testing.T) {
	names, _ := flags49Set()
	count := 0
	names.VisitAll(func(f *flag.Flag) {
		count++
		want := "unknown flag -" + f.Name + "; did you mean --" + f.Name + "?"
		for _, args := range [][]string{
			{"-" + f.Name},
			{"-" + f.Name, "1"},
			{"-" + f.Name + "=1"},
		} {
			set, got := flags49Set()
			flags49WantRefusal(t, args, flags49Parse(t, set, args), want)
			if *got != flags49Defaults() {
				t.Errorf("parseFlags(%q) set %+v, want nothing set by the one-dash form (ADR 0049 section 1)", args, *got)
			}
		}
	})
	if count != 11 {
		t.Errorf("the test's FlagSet has %d flags, want 11", count)
	}
}

// TestParseFlagsRefuses pins every row of ADR 0049 section 3's table, with the
// exact text, and the rules of section 1 that refuse an argument.
func TestParseFlagsRefuses(t *testing.T) {
	cases := []struct {
		row  string
		args []string
		want string
	}{
		{"one dash, long name", []string{"-bucket", "X"}, `unknown flag -bucket; did you mean --bucket?`},
		{"one dash, long name", []string{"-bucket=X"}, `unknown flag -bucket; did you mean --bucket?`},

		{"two dashes, a letter", []string{"--b", "X"}, `unknown flag --b; did you mean -b?`},
		{"two dashes, a letter", []string{"--b=X"}, `unknown flag --b; did you mean -b?`},
		{"two dashes, a letter", []string{"--V"}, `unknown flag --V; did you mean -V?`},

		{"unknown long flag", []string{"--foo=1"}, `unknown flag "--foo"`},
		{"unknown long flag", []string{"--foo"}, `unknown flag "--foo"`},
		{"unknown long flag, no abbreviation", []string{"--buck", "X"}, `unknown flag "--buck"`},
		{"unknown long flag, no --no- form", []string{"--no-verify-chunks"}, `unknown flag "--no-verify-chunks"`},
		{"unknown long flag, empty name", []string{"--=x"}, `unknown flag "--"`},
		{"unknown long flag, three dashes", []string{"---bucket"}, `unknown flag "---bucket"`},

		{"unknown letter", []string{"-x"}, `unknown flag "-x"`},
		{"unknown letter, =", []string{"-="}, `unknown flag "-="`},
		// The low byte of U+0162 is 0x62, the letter b: a parser that cuts the
		// character to a byte would take it for -b.
		{"unknown letter, not ASCII", []string{"-\u0162", "X"}, "unknown flag \"-\u0162\""},

		{"several characters", []string{"-foo"}, `unknown flag "-foo": a long flag takes two dashes`},
		{"several characters", []string{"-rx"}, `unknown flag "-rx": a long flag takes two dashes`},
		{"several characters", []string{"-r=true"}, `unknown flag "-r=true": a long flag takes two dashes`},
		{"several characters, a fault before h", []string{"-xh"}, `unknown flag "-xh": a long flag takes two dashes`},

		{"a letter with its value", []string{"-bX"}, `unknown flag "-bX": -b takes its value as the next argument, and a long flag takes two dashes`},
		{"a letter with its value", []string{"-b=X"}, `unknown flag "-b=X": -b takes its value as the next argument, and a long flag takes two dashes`},
		{"a letter with its value", []string{"-buckt"}, `unknown flag "-buckt": -b takes its value as the next argument, and a long flag takes two dashes`},
		{"a letter with its value, joined", []string{"-rbX"}, `unknown flag "-rbX": -b takes its value as the next argument, and a long flag takes two dashes`},

		{"no value", []string{"--bucket"}, `--bucket needs a value`},
		{"no value", []string{"-b"}, `-b needs a value`},
		{"no value, joined", []string{"-rb"}, `-b needs a value`},

		{"a next argument with -", []string{"--bucket", "--read-only"}, `--bucket needs a value, but the next argument is "--read-only": write --bucket=VALUE for a value that begins with -`},
		{"a next argument with -", []string{"-b", "--read-only"}, `-b needs a value, but the next argument is "--read-only": write --bucket=VALUE for a value that begins with -`},
		{"a next argument with -", []string{"--bucket", "-odd"}, `--bucket needs a value, but the next argument is "-odd": write --bucket=VALUE for a value that begins with -`},
		{"a next argument with -", []string{"--bucket", "--"}, `--bucket needs a value, but the next argument is "--": write --bucket=VALUE for a value that begins with -`},

		{"empty value", []string{"--listen", ""}, `--listen has an empty value`},
		{"empty value", []string{"--listen="}, `--listen has an empty value`},
		{"empty value, letter", []string{"-l", ""}, `-l has an empty value`},
		{"empty value, int", []string{"--chunk-size="}, `--chunk-size has an empty value`},
		{"empty value, boolean", []string{"--read-only="}, `--read-only has an empty value`},

		{"wrong kind", []string{"--chunk-size", "x"}, `invalid value "x" for --chunk-size: parse error`},
		{"wrong kind", []string{"--chunk-size=x"}, `invalid value "x" for --chunk-size: parse error`},
		{"wrong kind, duration", []string{"--commit-interval", "5"}, `invalid value "5" for --commit-interval: parse error`},
		{"wrong kind, boolean", []string{"--read-only=maybe"}, `invalid value "maybe" for --read-only: parse error`},
		{"wrong kind, too large", []string{"--chunk-size", "99999999999999999999"}, `invalid value "99999999999999999999" for --chunk-size: value out of range`},

		{"not a flag, before", []string{"x", "--read-only"}, `unexpected argument "x": strata takes only flags`},
		{"not a flag, between", []string{"--bucket", "B", "x", "--read-only"}, `unexpected argument "x": strata takes only flags`},
		{"not a flag, after", []string{"--bucket", "B", "x"}, `unexpected argument "x": strata takes only flags`},
		{"not a flag, after a boolean", []string{"--read-only", "false"}, `unexpected argument "false": strata takes only flags`},
		{"not a flag, - alone", []string{"-"}, `unexpected argument "-": strata takes only flags`},
		{"not a flag, empty", []string{""}, `unexpected argument "": strata takes only flags`},
		{"not a flag, after --", []string{"--", "--read-only"}, `unexpected argument "--read-only": strata takes only flags`},
		{"not a flag, after --", []string{"--", "x"}, `unexpected argument "x": strata takes only flags`},

		{"first of two faults", []string{"--foo", "--chunk-size", "x"}, `unknown flag "--foo"`},
		{"first of two faults", []string{"--chunk-size", "x", "--foo"}, `invalid value "x" for --chunk-size: parse error`},
		{"first of two faults", []string{"x", "-bucket", "B"}, `unexpected argument "x": strata takes only flags`},
		{"first of two faults", []string{"-bucket", "B", "x"}, `unknown flag -bucket; did you mean --bucket?`},
		{"a fault before help", []string{"--foo", "--help"}, `unknown flag "--foo"`},
	}
	for _, tc := range cases {
		t.Run(tc.row, func(t *testing.T) {
			set, _ := flags49Set()
			flags49WantRefusal(t, tc.args, flags49Parse(t, set, tc.args), tc.want)
		})
	}
}

// TestParseFlagsRefusedFormSetsNothing pins the danger that ADR 0049's
// Context names: a long flag with one dash is never read as letters, a letter
// takes no value in the same argument, and nothing after -- is a flag.
func TestParseFlagsRefusedFormSetsNothing(t *testing.T) {
	for _, args := range [][]string{
		{"-read-only"},
		{"-read-only", "X"},
		{"-bucket", "X"},
		{"-buckt", "X"},
		{"-bX"},
		{"-b=X"},
		{"--", "--read-only"},
	} {
		set, got := flags49Set()
		if err := flags49Parse(t, set, args); err == nil {
			t.Errorf("parseFlags(%q) = nil, want an error (ADR 0049 section 1)", args)
		}
		if want := flags49Defaults(); *got != want {
			t.Errorf("parseFlags(%q) set\n  got  %+v\n  want %+v, as before (ADR 0049 sections 1 and 3)", args, *got, want)
		}
	}
}

// TestParseFlagsKnowsOnlyTheFlagsOfItsSet pins ADR 0049 section 2: "A command
// line knows a letter only if it has the long flag."
func TestParseFlagsKnowsOnlyTheFlagsOfItsSet(t *testing.T) {
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"-r"}, `unknown flag "-r"`},
		{[]string{"-h"}, `unknown flag "-h"`},
		{[]string{"--r"}, `unknown flag "--r"`},
		{[]string{"--read-only"}, `unknown flag "--read-only"`},
		{[]string{"-rb", "X"}, `unknown flag "-rb": a long flag takes two dashes`},
		{[]string{"-read-only"}, `unknown flag "-read-only": a long flag takes two dashes`},
	} {
		set := flag.NewFlagSet("strata", flag.ContinueOnError)
		set.String("bucket", "", "`BUCKET` holding the filesystem")
		flags49WantRefusal(t, tc.args, flags49Parse(t, set, tc.args), tc.want)
	}
}

// TestWriteFlags pins the two lines of each flag (ADR 0049 section 5): sorted
// by long name, with "--" after exactly six characters, with a letter or
// without, and with a default unless it is empty or "false".
func TestWriteFlags(t *testing.T) {
	set := flag.NewFlagSet("strata", flag.ContinueOnError)
	set.Bool("verify-chunks", true, "check each chunk against its name")
	set.Int("snapshot-retention", -1, "snapshots to keep")
	set.String("region", "us-east-1", "`REGION` to sign requests for")
	set.Bool("read-only", false, "refuse every write")
	set.Int("max-dirty", 0, "unwritten data to hold, in `MiB`")
	set.String("bucket", "", "`BUCKET` holding the filesystem")

	want := strings.Join([]string{
		"  -b, --bucket BUCKET",
		"        BUCKET holding the filesystem",
		"      --max-dirty MiB",
		"        unwritten data to hold, in MiB (default 0)",
		"  -r, --read-only",
		"        refuse every write",
		"      --region REGION",
		"        REGION to sign requests for (default us-east-1)",
		"      --snapshot-retention int",
		"        snapshots to keep (default -1)",
		"      --verify-chunks",
		"        check each chunk against its name (default true)",
		"",
	}, "\n")

	var out bytes.Buffer
	if err := writeFlags(&out, set); err != nil {
		t.Fatalf("writeFlags error %q, want nil (ADR 0049 section 6)", err.Error())
	}
	if got := out.String(); got != want {
		t.Errorf("writeFlags wrote\n%s\nwant\n%s\n(ADR 0049 section 5)", got, want)
	}
}

// flags49Flag is one of strata's long flags, with a legal value for one that
// takes a value, and "" for one that is on or off.
type flags49Flag struct {
	name  string
	value string
}

// flags49Strata returns every long flag of the mount (ADR 0069 section 17).
func flags49Strata() []flags49Flag {
	return []flags49Flag{
		{"bucket", "some-directory"},
		{"endpoint", "http://127.0.0.1:9"},
		{"region", "us-east-1"},
		{"path-style", ""},
		{"listen", "127.0.0.1:0"},
		{"export", "/"},
		{"allow-root", ""},
		{"read-only", ""},
		{"verbose", ""},
		{"version", ""},
		{"help", ""},
		{"allow-unconditional-root", ""},
		{"commit-interval", "5s"},
		{"cache", "256"},
		{"max-dirty", "256"},
		{"key-file", "some-file"},
		{"async-namespace", ""},
	}
}

// flags49NoDirectory is the text of a mount whose local directory does not exist
// (ADR 0069 section 20).
func flags49NoDirectory(path string) string {
	return "the directory " + strconv.QuoteToASCII(path) +
		` of the bucket does not exist; check the path, or make a filesystem there with "strata admin create"`
}

// flags49Result is what one runMain gave.
type flags49Result struct {
	status int
	stdout string
	stderr string
}

// flags49Run runs runMain(args) in its own goroutine, which recovers a panic,
// and waits for it under flags49Bound. A hang or a panic fails the test.
func flags49Run(t *testing.T, args ...string) flags49Result {
	t.Helper()
	done := make(chan flags49Result, 1)
	panicked := make(chan any, 1)
	go func() {
		defer func() {
			if p := recover(); p != nil {
				panicked <- p
			}
		}()
		var stdout, stderr bytes.Buffer
		status := runMain(args, &stdout, &stderr)
		done <- flags49Result{status, stdout.String(), stderr.String()}
	}()
	select {
	case got := <-done:
		return got
	case p := <-panicked:
		t.Fatalf("runMain(%q) panicked with %v", args, p)
	case <-time.After(flags49Bound):
		t.Fatalf("runMain(%q) has not returned after %v, so it is hung or serves", args, flags49Bound)
	}
	return flags49Result{}
}

// flags49WantParserRefusal requires what ADR 0049 section 4 says of a fault
// that parseFlags finds: status 2, nothing on stdout, and on stderr the error
// and the hint, and nothing else.
func flags49WantParserRefusal(t *testing.T, args []string, got flags49Result, text string) {
	t.Helper()
	if got.status != 2 {
		t.Errorf("runMain(%q) = %d, want 2 for a refused command line (ADR 0049 section 4)", args, got.status)
	}
	if got.stdout != "" {
		t.Errorf("runMain(%q) stdout = %q, want it empty (ADR 0049 section 4)", args, got.stdout)
	}
	if want := "strata: " + text + "\n" + flags49Hint; got.stderr != want {
		t.Errorf("runMain(%q) stderr\n  got  %q\n  want %q\n(ADR 0049 sections 3 and 4)", args, got.stderr, want)
	}
}

// flags49WantOwnRefusal requires what ADR 0049 section 4 says of a refusal by
// strata's own checks: status 2, nothing on stdout, and stderr that begins
// with the record "starting" and ends with the error and the hint. It returns
// the error's text.
func flags49WantOwnRefusal(t *testing.T, args []string, got flags49Result) string {
	t.Helper()
	if got.status != 2 {
		t.Errorf("runMain(%q) = %d, want 2 for a refused command line (ADR 0049 section 4)", args, got.status)
	}
	if got.stdout != "" {
		t.Errorf("runMain(%q) stdout = %q, want it empty (ADR 0049 section 4)", args, got.stdout)
	}
	rest, ok := strings.CutSuffix(got.stderr, "\n"+flags49Hint)
	if !ok {
		t.Errorf("runMain(%q) stderr = %q, want its last line to be %q (ADR 0049 section 4)", args, got.stderr, flags49Hint)
		return got.stderr
	}
	lines := strings.Split(rest, "\n")
	if !strings.Contains(lines[0], "msg=starting") {
		t.Errorf("runMain(%q) stderr = %q, want the record \"starting\" first (ADR 0035 section 4)", args, got.stderr)
	}
	text, ok := strings.CutPrefix(lines[len(lines)-1], "strata: ")
	if !ok {
		t.Errorf("runMain(%q) stderr = %q, want the line before the hint to begin with %q (ADR 0049 sections 3 and 4)", args, got.stderr, "strata: ")
	}
	return text
}

// flags49WantAbsent requires that path does not exist.
func flags49WantAbsent(t *testing.T, args []string, path string) {
	t.Helper()
	if _, err := os.Lstat(path); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("after runMain(%q), os.Lstat(%q) error = %v, want that it does not exist: nothing is created (ADR 0049 section 4)", args, path, err)
	}
}

// flags49WantVersion requires the version line alone and status 0.
func flags49WantVersion(t *testing.T, args []string, got flags49Result) {
	t.Helper()
	if got.status != 0 {
		t.Errorf("runMain(%q) = %d, want 0 (ADR 0049 section 4)", args, got.status)
	}
	if want := currentBuild().String() + "\n"; got.stdout != want {
		t.Errorf("runMain(%q) stdout = %q, want %q (ADR 0049 section 4, ADR 0035 section 3)", args, got.stdout, want)
	}
	if got.stderr != "" {
		t.Errorf("runMain(%q) stderr = %q, want it empty (ADR 0049 section 4)", args, got.stderr)
	}
}

// TestRunMainAcceptsEveryFlag pins ADR 0049 section 7: every flag that strata
// has is accepted with two dashes. --version after it makes the run end
// without a mount. --help is TestRunMainHelp's.
func TestRunMainAcceptsEveryFlag(t *testing.T) {
	t.Chdir(t.TempDir())
	for _, f := range flags49Strata() {
		if f.name == "help" {
			continue
		}
		t.Run(f.name, func(t *testing.T) {
			forms := [][]string{
				{"--" + f.name, "--version"},
				{"--" + f.name + "=true", "--version"},
			}
			if f.value != "" {
				forms = [][]string{
					{"--" + f.name, f.value, "--version"},
					{"--" + f.name + "=" + f.value, "--version"},
				}
			}
			for _, args := range forms {
				flags49WantVersion(t, args, flags49Run(t, args...))
			}
		})
	}
}

// TestRunMainAcceptsEveryLetter pins ADR 0049 section 2 on strata's own flags.
// -h is TestRunMainHelp's.
func TestRunMainAcceptsEveryLetter(t *testing.T) {
	t.Chdir(t.TempDir())
	for _, args := range [][]string{
		{"-b", "X", "--version"},
		{"-e", "X", "--version"},
		{"-l", "X", "--version"},
		{"-r", "--version"},
		{"-v", "--version"},
		{"-V"},
	} {
		flags49WantVersion(t, args, flags49Run(t, args...))
	}
}

// TestRunMainRefusesTheOneDashForm pins ADR 0049 section 7: every flag that
// strata has is refused with one dash, and the error names the right form.
// --version after it makes a build that accepts the old form end by itself.
func TestRunMainRefusesTheOneDashForm(t *testing.T) {
	t.Chdir(t.TempDir())
	for _, f := range flags49Strata() {
		t.Run(f.name, func(t *testing.T) {
			args := []string{"-" + f.name}
			if f.value != "" {
				args = append(args, f.value)
			}
			args = append(args, "--version")
			flags49WantParserRefusal(t, args, flags49Run(t, args...),
				"unknown flag -"+f.name+"; did you mean --"+f.name+"?")
		})
	}
}

// TestRunMainRefusesTheFlagsThatWent pins ADR 0069 section 17 on the whole command
// line: a flag that moved to strata admin create, or went, is refused where it
// stands, and the first ones have the hint that lists the commands. The other forms
// of these flags are in mount_flags_test.go. No command line here has a bucket, so
// that a build that still takes the flag ends by itself.
func TestRunMainRefusesTheFlagsThatWent(t *testing.T) {
	const commands = "Run \"strata admin --help\" to list the commands.\n"
	for _, tc := range []struct {
		args       []string
		text, hint string
	}{
		{[]string{"--chunk-size", "4"}, `--chunk-size is now a flag of "strata admin create"`, commands},
		{[]string{"--uid", "5"}, `--uid is now a flag of "strata admin create"`, commands},
		{[]string{"--gid", "5"}, `--gid is now a flag of "strata admin create"`, commands},
		{[]string{"--snapshot-retention", "5"}, "--snapshot-retention is gone: strata keeps the last 16 states, and no flag changes that", flags49Hint},
		{[]string{"--verify-chunks"}, "--verify-chunks is gone: strata checks every block that it fetches", flags49Hint},
	} {
		got := flags49Run(t, tc.args...)
		if want := "strata: " + tc.text + "\n" + tc.hint; got.status != 2 || got.stdout != "" || got.stderr != want {
			t.Errorf("runMain(%q) = %d with stdout %q and stderr\n  %q\nwant 2, nothing and\n  %q\n(ADR 0069 section 17)", tc.args, got.status,
				got.stdout, got.stderr, want)
		}
	}
}

// flags49HelpHead is how the help of the mount begins.
const flags49HelpHead = `strata - an S3-backed filesystem served over loopback NFSv3

The whole filesystem lives in one bucket. File contents are stored in blocks
named by a hash of their bytes, so identical data is stored once and a modified
block lands at a new key instead of overwriting the old one. Exactly one object
is ever changed: fsinfo, swapped with a conditional write, which advances the
filesystem atomically from one consistent state to the next.
`

// TestRunMainHelp pins ADR 0049 sections 4 and 5: the help goes to standard
// output with status 0, lists every flag with two dashes, and spells no long
// flag with one. It begins with flags49HelpHead, and lists no flag that left the
// mount (ADR 0069 section 17).
func TestRunMainHelp(t *testing.T) {
	oneDash := regexp.MustCompile(`(?m)(?:^|[^A-Za-z0-9_-])-[A-Za-z][A-Za-z0-9_-]+`)
	flagLine := func(name string) *regexp.Regexp {
		return regexp.MustCompile(`(?m)^(?:  -[A-Za-z],|     ) --` + regexp.QuoteMeta(name) + `(?: |$)`)
	}
	for _, args := range [][]string{{"--help"}, {"-h"}} {
		t.Run(args[0], func(t *testing.T) {
			got := flags49Run(t, args...)
			if got.status != 0 {
				t.Errorf("runMain(%q) = %d, want 0 (ADR 0049 section 4)", args, got.status)
			}
			if got.stderr != "" {
				t.Errorf("runMain(%q) stderr = %q, want it empty (ADR 0049 section 4)", args, got.stderr)
			}
			for _, want := range []string{
				"  strata --bucket BUCKET [flags]\n",
				"  strata --version\n",
				"\n  -b, --bucket BUCKET\n",
				"\n  -e, --endpoint ",
				"\n  -h, --help\n",
				"\n  -l, --listen ",
				"\n  -r, --read-only\n",
				"\n  -v, --verbose\n",
				"\n  -V, --version\n",
			} {
				if !strings.Contains(got.stdout, want) {
					t.Errorf("runMain(%q) stdout does not contain %q (ADR 0049 sections 2 and 5). It is:\n%s", args, want, got.stdout)
				}
			}
			if !strings.HasPrefix(got.stdout, flags49HelpHead) {
				t.Errorf("runMain(%q) stdout does not begin with\n%s\nIt is:\n%s", args, flags49HelpHead, got.stdout)
			}
			for _, f := range flags49Strata() {
				if !flagLine(f.name).MatchString(got.stdout) {
					t.Errorf("runMain(%q) stdout has no line for --%s (ADR 0049 section 5). It is:\n%s", args, f.name, got.stdout)
				}
			}
			for _, name := range []string{"chunk-size", "uid", "gid", "snapshot-retention", "verify-chunks"} {
				if flagLine(name).MatchString(got.stdout) {
					t.Errorf("runMain(%q) stdout has a line for --%s, want none (ADR 0069 section 17). It is:\n%s", args, name, got.stdout)
				}
			}
			for _, word := range oneDash.FindAllString(got.stdout, -1) {
				t.Errorf("runMain(%q) stdout contains %q, want no long flag with one dash (ADR 0049 section 5)", args, word)
			}
		})
	}
}

// TestRunMainWithoutArguments pins ADR 0049 sections 3 and 4: a missing bucket
// is a refused command line. Without a bucket there is nothing to serve.
func TestRunMainWithoutArguments(t *testing.T) {
	text := flags49WantOwnRefusal(t, nil, flags49Run(t))
	if want := "--bucket is required"; text != want {
		t.Errorf("runMain with no arguments: error %q, want %q (ADR 0049 section 3)", text, want)
	}
}

// TestRunMainOwnChecksAreUsageErrors pins ADR 0049 section 4: each refusal of
// ADRs 0009, 0036 and 0069 that looks only at the values of the flags gives 2,
// names its flag with two dashes, and comes before anything is touched. The
// missing directory makes a build that does not refuse end by itself. The refusals
// of --chunk-size, --uid and --gid are now those of strata admin create, in
// create_command_test.go.
func TestRunMainOwnChecksAreUsageErrors(t *testing.T) {
	t.Setenv("AWS_ACCESS_KEY_ID", "")
	t.Setenv("AWS_SECRET_ACCESS_KEY", "")
	missing := filepath.Join(t.TempDir(), "missing")
	for _, tc := range []struct {
		name  string
		args  []string
		flags []string // the flags that the error names
		exact string   // the whole error, or "" where only the flags are pinned
	}{
		{"key prefix", []string{"--bucket", "s3://b/p", "--read-only"}, []string{"--bucket"}, ""},
		{"commit interval", []string{"--bucket", missing, "--read-only", "--commit-interval", "-5s"}, []string{"--commit-interval"}, ""},
		{"cache", []string{"--bucket", missing, "--read-only", "--cache", "-1"}, []string{"--cache"}, "--cache -1 is negative: give a size in MiB, or 0 for no cache"},
		{"max dirty", []string{"--bucket", missing, "--read-only", "--max-dirty", "0"}, []string{"--max-dirty"}, "--max-dirty 0 would hold unsaved changes without a limit: give a size in MiB, at least 10"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			text := flags49WantOwnRefusal(t, tc.args, flags49Run(t, tc.args...))
			if tc.exact != "" && text != tc.exact {
				t.Errorf("runMain(%q) error %q, want %q (ADR 0049 section 4)", tc.args, text, tc.exact)
			}
			for _, name := range tc.flags {
				if !strings.Contains(text, name) {
					t.Errorf("runMain(%q) error %q, want it to contain %q (ADR 0049 section 3)", tc.args, text, name)
				}
			}
			flags49WantAbsent(t, tc.args, missing)
		})
	}
}

// TestRunMainFailuresThatAreNotUsageErrors pins ADR 0049 section 4: "A missing
// local directory under --read-only, or a missing credential, still gives 1",
// and the hint is only for a refused command line. A writable mount of a missing
// directory gives the same, since no mount makes one (ADR 0069 sections 16 and 20).
func TestRunMainFailuresThatAreNotUsageErrors(t *testing.T) {
	t.Setenv("AWS_ACCESS_KEY_ID", "")
	t.Setenv("AWS_SECRET_ACCESS_KEY", "")
	missing := filepath.Join(t.TempDir(), "missing")
	for _, tc := range []struct {
		name string
		args []string
		want string
	}{
		{"missing directory", []string{"--listen", "127.0.0.1:0", "--bucket", missing}, "\nstrata: " + flags49NoDirectory(missing) + "\n"},
		{"missing directory, read-only", []string{"--read-only", "--bucket", missing}, "\nstrata: " + flags49NoDirectory(missing) + "\n"},
		// The endpoint keeps a build that does not refuse off the network.
		{"missing credential", []string{"--bucket", "s3://b", "--endpoint", "http://127.0.0.1:9", "--read-only"}, "AWS_ACCESS_KEY_ID"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := flags49Run(t, tc.args...)
			if got.status != 1 {
				t.Errorf("runMain(%q) = %d, want 1 (ADR 0049 section 4). Its stderr:\n%s", tc.args, got.status, got.stderr)
			}
			if !strings.Contains(got.stderr, tc.want) {
				t.Errorf("runMain(%q) stderr = %q, want it to contain %q (ADR 0049 sections 3 and 4)", tc.args, got.stderr, tc.want)
			}
			if strings.Contains(got.stderr, "--help") {
				t.Errorf("runMain(%q) stderr = %q, want no line about --help: the command line is not wrong (ADR 0049 section 4)", tc.args, got.stderr)
			}
			flags49WantAbsent(t, tc.args, missing)
		})
	}
}

// TestRunMainRefusedCommandLineCreatesNothing pins ADR 0049 section 7: "a
// refused command line creates no local directory". The working directory is
// the empty one that holds the missing path, so that a directory "ucket",
// which the old form would name if it were read as letters, shows too.
// The missing directory makes a build that does not refuse end by itself. The case
// with --cache is refused by strata's own checks, those before it by parseFlags. The
// last one is no refused command line but a writable mount, which makes no directory
// either (ADR 0069 section 16).
func TestRunMainRefusedCommandLineCreatesNothing(t *testing.T) {
	base := t.TempDir()
	t.Chdir(base)
	missing := filepath.Join(base, "missing")
	const (
		oldForm = `unknown flag -bucket; did you mean --bucket?`
		stray   = `unexpected argument "x": strata takes only flags`
	)
	const (
		parser = iota // refused by parseFlags
		own           // refused by strata's own checks, after the record "starting"
		fails         // not refused: the mount fails with status 1
	)
	for _, tc := range []struct {
		args []string
		want string
		how  int
	}{
		{[]string{"-bucket", missing, "--read-only"}, oldForm, parser},
		{[]string{"-bucket=" + missing, "--read-only"}, oldForm, parser},
		{[]string{"--read-only", "-bucket", missing}, oldForm, parser},
		{[]string{"--bucket", missing, "--read-only", "x"}, stray, parser},
		{[]string{"--read-only", "--bucket", missing, "x", "--verbose"}, stray, parser},
		{[]string{"--read-only", "-buckt", missing}, `unknown flag "-buckt": -b takes its value as the next argument, and a long flag takes two dashes`, parser},
		{[]string{"--bucket", missing, "--cache", "-1"}, "--cache -1 is negative: give a size in MiB, or 0 for no cache", own},
		{[]string{"--listen", "127.0.0.1:0", "--bucket", missing}, flags49NoDirectory(missing), fails},
	} {
		got := flags49Run(t, tc.args...)
		switch tc.how {
		case parser:
			flags49WantParserRefusal(t, tc.args, got, tc.want)
		case own:
			if text := flags49WantOwnRefusal(t, tc.args, got); text != tc.want {
				t.Errorf("runMain(%q) error %q, want %q (ADR 0049 section 4)", tc.args, text, tc.want)
			}
		case fails:
			if got.status != 1 || !strings.HasSuffix(got.stderr, "\nstrata: "+tc.want+"\n") {
				t.Errorf("runMain(%q) = %d with stderr %q, want 1 and the error %q last (ADR 0069 section 20)", tc.args, got.status, got.stderr,
					tc.want)
			}
		}
		flags49WantAbsent(t, tc.args, missing)
		entries, err := os.ReadDir(base)
		if err != nil {
			t.Fatalf("os.ReadDir(%q): %v", base, err)
		}
		for _, e := range entries {
			t.Errorf("after runMain(%q), the working directory holds %q, want it empty (ADR 0049 sections 4 and 7)", tc.args, e.Name())
		}
	}
}
