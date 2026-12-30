//go:build unix

package main

// Clean-room tests of the refusal of a --bucket that begins like a URL of another
// scheme, issue #189, written without reading the implementation, from
// docs/adr/0067-a-filesystem-has-a-level-that-only-rises-and-strata-create-writes-fsinfo-last.md:
// the last part of section 6, and test 32 of section 13. The rows that ADR 0036
// section 1 pins are in bucket_spec_test.go. The helpers cmd46*, cr67* and sf76* are
// in files that are only for unix, and so is this one.
//
// As in flags_test.go, no command line here may be able to serve: a mount carries
// --cache -1, which is refused before anything is opened (ADR 0069 section 17), or
// --read-only with a directory that does not exist.

import (
	"maps"
	"strconv"
	"strings"
	"testing"
)

// bs67Refused are the specs of test 32 that begin like a URL.
var bs67Refused = []string{
	"S3://b",
	"s3:/b",
	"gs://b",
	"http://h/b",
	"FILE:///d",
	"file:/d",
	"a:/b",
	"a+b-c.d1:/x",
	"s3:/",
	"s3:/b/c",
}

// bs67Text is the whole error for spec (ADR 0067 section 6).
func bs67Text(spec string) string {
	return "--bucket " + strconv.Quote(spec) + " begins like a URL, and strata knows only s3:// and file://; " +
		"for a directory with such a name, give ./" + spec
}

// TestBucketSpecOfAnotherSchemeIsRefused is test 32 of ADR 0067 for the helper: the
// zero bucketRef, and exactly the text of section 6.
func TestBucketSpecOfAnotherSchemeIsRefused(t *testing.T) {
	const example = `--bucket "S3://b" begins like a URL, and strata knows only s3:// and file://; for a directory with such a name, give ./S3://b`
	if got := bs67Text("S3://b"); got != example {
		t.Fatalf("setup: this test wants the text\n  %s\nand ADR 0067 section 6 has\n  %s", got, example)
	}
	for _, spec := range bs67Refused {
		got, err := parseBucketSpec(spec)
		if got != (bucketRef{}) {
			t.Errorf("parseBucketSpec(%q) = %+v, want the zero bucketRef (ADR 0067 section 6)", spec, got)
		}
		if err == nil {
			t.Errorf("parseBucketSpec(%q) gave no error, want a refusal (ADR 0067 section 6)", spec)
		} else if want := bs67Text(spec); err.Error() != want {
			t.Errorf("parseBucketSpec(%q) error\n  got  %s\n  want %s\n(ADR 0067 section 6)", spec, err.Error(), want)
		}
	}
}

// TestBucketSpecThatIsStillAPath is test 32 of ADR 0067 for what the rule leaves
// alone: each is a directory, kept as given.
func TestBucketSpecThatIsStillAPath(t *testing.T) {
	for _, tc := range []struct{ spec, dir, why string }{
		{"./s3:/b", "./s3:/b", "it begins with a dot, and is what the error tells the operator to give"},
		{"./S3://b", "./S3://b", "it begins with a dot, and is what the error tells the operator to give"},
		{"/a:/b", "/a:/b", "it begins with a slash"},
		{"a b:/c", "a b:/c", "a space is not in the name of a scheme"},
		{"1a:/b", "1a:/b", "it begins with a digit"},
		{":/b", ":/b", "nothing is before the colon"},
		{"a:b", "a:b", "no slash follows the colon"},
		{"s3:b", "s3:b", "no slash follows the colon"},
		{"a_b:/c", "a_b:/c", "an underscore is not in the name of a scheme"},
		{"dir/a:/b", "dir/a:/b", "a slash comes before the colon"},
		{"file:///d", "/d", "file:// is known, and is removed"},
		{"file://s3:/b", "s3:/b", "what follows file:// is not judged as a scheme"},
	} {
		got, err := parseBucketSpec(tc.spec)
		if err != nil {
			t.Errorf("parseBucketSpec(%q) error %q, want none: %s (ADR 0067 section 6)", tc.spec, err.Error(), tc.why)
		} else if want := (bucketRef{localDir: tc.dir}); got != want {
			t.Errorf("parseBucketSpec(%q) = %+v, want %+v: %s (ADR 0067 section 6)", tc.spec, got, want, tc.why)
		}
	}
}

// bs67Line is a way to give strata a bucket, with the hint that follows a refusal.
type bs67Line struct {
	name string
	args func(spec string) []string
	hint string
}

// bs67Lines are the mount's command lines and one for each command. A mount without
// --cache -1 is not here, since a build that takes the spec for a path would serve
// where the directory exists.
func bs67Lines() []bs67Line {
	lines := []bs67Line{
		{"mount", func(spec string) []string { return []string{"--bucket", spec, "--cache", "-1"} }, flags49Hint},
		{"mount, with the letter", func(spec string) []string { return []string{"-b", spec, "--cache", "-1"} }, flags49Hint},
		{"create", func(spec string) []string { return []string{"admin", "create", "--bucket", spec, "--no-encryption"} }, cr67Hint},
	}
	for _, name := range cmd46Names {
		lines = append(lines, bs67Line{name, func(spec string) []string { return []string{"admin", name, "--bucket", spec} },
			cmd46Hint(name)})
	}
	return lines
}

// bs67WantRefusal runs strata in the working directory, and requires a refused command
// line with exactly text, and that nothing in the working directory changes.
func bs67WantRefusal(t *testing.T, args []string, hint, text string) {
	t.Helper()
	before := cmd46Tree(t, ".")
	got := flags49Run(t, args...)
	if after := cmd46Tree(t, "."); !maps.Equal(after, before) {
		t.Errorf("runMain(%q) changed the working directory\n  from %q\n  to   %q\nwant nothing created or written (ADR 0067 section 6, "+
			"ADR 0049 section 4)", args, before, after)
	}
	if got.status != 2 || got.stdout != "" {
		t.Errorf("runMain(%q) = %d with stdout %q, want 2 and nothing (ADR 0067 section 6, ADR 0049 section 4)", args, got.status,
			got.stdout)
	}
	body, ok := strings.CutSuffix(got.stderr, hint)
	if !ok {
		t.Errorf("runMain(%q) stderr = %q, want its last line to be %q (ADR 0049 section 4)", args, got.stderr, hint)
		return
	}
	errs := cmd46Errors(t, strconv.Quote(strings.Join(args, " ")), body)
	if len(errs) != 1 || errs[0] != text {
		t.Errorf("runMain(%q) printed the errors\n  got  %q\n  want %q alone\n(ADR 0067 section 6)", args, errs, text)
	}
}

// bs67Workdir makes a new, empty working directory for the test. Without credentials,
// a build that takes S3:// for s3:// sends no request.
func bs67Workdir(t *testing.T) {
	t.Helper()
	t.Setenv("AWS_ACCESS_KEY_ID", "")
	t.Setenv("AWS_SECRET_ACCESS_KEY", "")
	t.Chdir(t.TempDir())
}

// TestEveryCommandRefusesAnotherScheme is test 32 of ADR 0067 for each command: status
// 2 and the text, and no directory is made. A command that opened the bucket first
// would say that the directory is missing, with status 1.
func TestEveryCommandRefusesAnotherScheme(t *testing.T) {
	lines := append(bs67Lines(), bs67Line{"read-only mount", func(spec string) []string {
		return []string{"--read-only", "--bucket", spec}
	}, flags49Hint})
	for _, line := range lines {
		t.Run(line.name, func(t *testing.T) {
			for _, spec := range bs67Refused {
				t.Run(strconv.Quote(spec), func(t *testing.T) {
					bs67Workdir(t)
					bs67WantRefusal(t, line.args(spec), line.hint, bs67Text(spec))
				})
			}
		})
	}
}

// TestEveryCommandRefusesAnotherSchemeBesideSuchADirectory is the same where the
// directory exists and holds a sound filesystem, so that opening it would succeed. The
// refusal looks only at the command line. The same directory opens under the name that
// the error tells the operator to give.
func TestEveryCommandRefusesAnotherSchemeBesideSuchADirectory(t *testing.T) {
	const spec = "S3://b"
	for _, line := range bs67Lines() {
		t.Run(line.name, func(t *testing.T) {
			bs67Workdir(t)
			dir := "./" + spec
			cr67Make(t, dir, "")
			bs67WantRefusal(t, line.args(spec), line.hint, bs67Text(spec))
			sf76WantSound(t, dir)
		})
	}
}

// TestARefusedSchemePrintsOneASCIILine is ADR 0051 section 6 for this refusal, which
// repeats the spec twice, once without quotes: the error is one ASCII line.
func TestARefusedSchemePrintsOneASCIILine(t *testing.T) {
	spec := "S3://b\n" + string(rune(0x1b)) + "[31m" + string(rune(0xe4))
	quoted := strconv.QuoteToASCII(spec)
	text := "--bucket " + quoted + " begins like a URL, and strata knows only s3:// and file://; " +
		"for a directory with such a name, give ./" + quoted[1:len(quoted)-1]
	for _, line := range bs67Lines() {
		t.Run(line.name, func(t *testing.T) {
			bs67Workdir(t)
			bs67WantRefusal(t, line.args(spec), line.hint, text)
		})
	}
}
