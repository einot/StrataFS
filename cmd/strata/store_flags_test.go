//go:build unix

package main

// Clean-room tests of the flags for the store, --endpoint, --region and
// --path-style, issues #323 and #258, written without reading the implementation,
// from
// docs/adr/0076-a-flag-for-the-store-needs-an-s3-bucket-and-an-endpoint-names-only-a-server.md:
// sections 1 to 4, and tests E6 to E11 of section 5. The function that judges an
// endpoint is tested in internal/store/endpoint_test.go.
//
// The helpers flags49* are in flags_test.go, cmd46* in commands_test.go, vc46* in
// verify_command_test.go, bs67* in bucket_scheme_test.go and cr67* in
// create_helpers_test.go. That last file is only for unix, and so is this one.
//
// No command line here may be able to serve, also with a build that does not have
// the rules of ADR 0076: a mount carries --check, or --read-only with a directory
// that does not exist, or --chunk-size 1, which is refused before anything is opened
// (ADR 0049 section 4). No test contacts anything: a run with an S3 bucket has no
// credentials.

import (
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

const (
	// The two texts of ADR 0076 section 2, as the command line prints them.
	sf76User = `--endpoint holds "@": strata takes no user name or password in the URL, only credentials in the environment`
	sf76Form = "--endpoint is not of the form http://HOST[:PORT] or https://HOST[:PORT]"

	// sf76Sound is an endpoint that section 2 accepts, and where nobody listens.
	sf76Sound = "http://127.0.0.1:9"

	// sf76Secret is an endpoint that holds a password.
	sf76Secret = "https://user:secret@s3.example.net"

	// sf76S3 is a --bucket that is no directory.
	sf76S3 = "s3://strata-test"
)

// sf76Line is a way to give strata a bucket: what stands before --bucket and the
// flags for the store, what stands after them, and the line that follows a refusal.
type sf76Line struct {
	name   string
	first  []string
	last   []string
	hint   string
	create bool // it runs runCreate, which no command line reaches yet
}

// sf76Lines are the mount with --check, and each command.
func sf76Lines() []sf76Line {
	lines := []sf76Line{{"check", nil, []string{"--check"}, flags49Hint, false}}
	for _, name := range cmd46Names {
		lines = append(lines, sf76Line{name, []string{name}, nil, cmd46Hint(name), false})
	}
	return append(lines, sf76Line{"create", nil, []string{"--no-encryption"}, cr67Hint, true})
}

// sf76ReadOnly is the mount with --read-only. Its directory must not exist.
func sf76ReadOnly() sf76Line {
	return sf76Line{"read-only mount", nil, []string{"--read-only"}, flags49Hint, false}
}

// args is the command line for the bucket spec and the flags of extra.
func (l sf76Line) args(spec string, extra ...string) []string {
	return slices.Concat(l.first, []string{"--bucket=" + spec}, extra, l.last)
}

// sf76Workdir makes a new, empty working directory for the test, in a directory of
// its own, so that "../x" is a path of the test too. The environment holds no
// credentials.
func sf76Workdir(t *testing.T) {
	t.Helper()
	bs67Workdir(t)
	if err := os.Mkdir("work", 0o755); err != nil {
		t.Fatalf("setup: Mkdir: %v", err)
	}
	t.Chdir("work")
}

// sf76Filesystem makes a sound filesystem in the directory dir.
func sf76Filesystem(t *testing.T, dir string) {
	t.Helper()
	key, stored := cmd46Stored(t, 7)
	cmd46Put(t, dir, key, stored)
	cmd46PutRoot(t, dir, 2, 7, 12345, key, "host/1")
	cmd46Want(t, "setup: strata snapshots of "+dir, cmd46Run(t, "snapshots", dir), 0, cmd46Line(7, key, "yes"), "")
}

// sf76Text is the whole error of ADR 0076 section 1 for the bucket spec and the
// long names of the flags. With advice, spec can be the name of a bucket.
func sf76Text(spec string, advice bool, names ...string) string {
	verb, leave := "are", "leave them out"
	if len(names) == 1 {
		verb, leave = "is", "leave out "+names[0]
	}
	last := len(names) - 1
	list := names[last]
	if last > 0 {
		list = strings.Join(names[:last], ", ") + " and " + list
	}
	if advice {
		leave = "give --bucket s3://" + spec + ", or " + leave
	}
	return "--bucket " + strconv.QuoteToASCII(spec) + " is a local directory, but " + list + " " + verb + " only for an S3 bucket: " + leave
}

// sf76WantRefusal runs a command line in the working directory of sf76Workdir, and
// requires what ADR 0076 section 3 says of a refusal: status 2, nothing on stdout,
// the record "starting" first, exactly text as the only error, the hint last, and
// nothing created or changed. It returns the outputs.
func sf76WantRefusal(t *testing.T, line sf76Line, args []string, text string) flags49Result {
	t.Helper()
	const ref = "ADR 0076 section 3"
	what := fmt.Sprintf("strata %s, %q", line.name, args)
	before := cmd46Tree(t, "..")
	var got flags49Result
	if line.create {
		got = cr67Run(t, t.Context(), cr67NoOpen(t, what, ref), args...)
	} else {
		got = flags49Run(t, args...)
	}
	if after := cmd46Tree(t, ".."); !maps.Equal(after, before) {
		t.Errorf("%s changed the files\n  from %q\n  to   %q\nwant nothing created or changed (%s)", what, before, after, ref)
	}
	if got.status != 2 || got.stdout != "" {
		t.Errorf("%s = %d with stdout %q, want 2 and nothing (%s)", what, got.status, got.stdout, ref)
	}
	cmd46WantASCII(t, what+": stderr", got.stderr)
	body, ok := strings.CutSuffix(got.stderr, line.hint)
	if !ok {
		t.Errorf("%s: stderr = %q, want its last line to be %q (%s)", what, got.stderr, line.hint, ref)
		return got
	}
	if first, _, _ := strings.Cut(body, "\n"); !strings.Contains(first, "msg=starting") {
		t.Errorf("%s: stderr = %q, want the record \"starting\" first (%s)", what, got.stderr, ref)
	}
	if errs := cmd46Errors(t, what, body); len(errs) != 1 || errs[0] != text {
		t.Errorf("%s printed the errors\n  got  %q\n  want %q alone\n(ADR 0076 sections 1 and 2)", what, errs, text)
	}
	return got
}

// TestStoreFlagTexts compares sf76Text, which the other tests use, with the five
// texts of the table in ADR 0076 section 1.
func TestStoreFlagTexts(t *testing.T) {
	const e, r, p = "--endpoint", "--region", "--path-style"
	for _, tc := range []struct{ got, want string }{
		{sf76Text("my-fs", true, e), `--bucket "my-fs" is a local directory, but --endpoint is only for an S3 bucket: give --bucket s3://my-fs, or leave out --endpoint`},
		{sf76Text("my-fs", true, e, p), `--bucket "my-fs" is a local directory, but --endpoint and --path-style are only for an S3 bucket: give --bucket s3://my-fs, or leave them out`},
		{sf76Text("my-fs", true, e, r, p), `--bucket "my-fs" is a local directory, but --endpoint, --region and --path-style are only for an S3 bucket: give --bucket s3://my-fs, or leave them out`},
		{sf76Text("/srv/strata", false, e), `--bucket "/srv/strata" is a local directory, but --endpoint is only for an S3 bucket: leave out --endpoint`},
		{sf76Text("/srv/strata", false, e, r), `--bucket "/srv/strata" is a local directory, but --endpoint and --region are only for an S3 bucket: leave them out`},
	} {
		if tc.got != tc.want {
			t.Errorf("setup: the tests want the text\n  %s\nand ADR 0076 section 1 has\n  %s", tc.got, tc.want)
		}
	}
}

// TestStoreFlagsNeedAnS3Bucket is E6 of ADR 0076: each command and the mount, with
// a local directory and each of the seven sets of the three flags. The flags are
// given in the opposite order of the one in which the text names them.
func TestStoreFlagsNeedAnS3Bucket(t *testing.T) {
	sets := []struct{ extra, names []string }{
		{[]string{"--endpoint", sf76Sound}, []string{"--endpoint"}},
		{[]string{"--region", "eu-north-1"}, []string{"--region"}},
		{[]string{"--path-style"}, []string{"--path-style"}},
		{[]string{"--region", "eu-north-1", "--endpoint", sf76Sound}, []string{"--endpoint", "--region"}},
		{[]string{"--path-style", "--endpoint", sf76Sound}, []string{"--endpoint", "--path-style"}},
		{[]string{"--path-style", "--region", "eu-north-1"}, []string{"--region", "--path-style"}},
		{[]string{"--path-style", "--region", "eu-north-1", "--endpoint", sf76Sound}, []string{"--endpoint", "--region", "--path-style"}},
	}
	for _, exists := range []bool{false, true} {
		lines := sf76Lines()
		if !exists {
			lines = append(lines, sf76ReadOnly())
		}
		for _, line := range lines {
			for _, set := range sets {
				t.Run(fmt.Sprintf("exists %v/%s/%s", exists, line.name, strings.Join(set.names, " ")), func(t *testing.T) {
					sf76Workdir(t)
					if exists {
						sf76Filesystem(t, "my-fs")
					}
					sf76WantRefusal(t, line, line.args("my-fs", set.extra...), sf76Text("my-fs", true, set.names...))
					sf76WantRefusal(t, line, line.args("./my-fs", set.extra...), sf76Text("./my-fs", false, set.names...))
				})
			}
		}
	}
}

// TestStoreFlagsCountAsGiven is E7 of ADR 0076: a flag counts if it is on the
// command line, whatever its value, and it is named once, by its long name.
func TestStoreFlagsCountAsGiven(t *testing.T) {
	for _, tc := range []struct {
		name         string
		extra, names []string
	}{
		{"the default region", []string{"--region", "us-east-1"}, []string{"--region"}},
		{"path style off", []string{"--path-style=false"}, []string{"--path-style"}},
		{"both defaults", []string{"--path-style=false", "--region=us-east-1"}, []string{"--region", "--path-style"}},
		{"the letter", []string{"-e", sf76Sound}, []string{"--endpoint"}},
		{"the letter and the long name", []string{"-e", sf76Sound, "--endpoint", sf76Sound}, []string{"--endpoint"}},
		{"region twice", []string{"--region", "eu-north-1", "--region", "us-east-1"}, []string{"--region"}},
		{"path style on and off", []string{"--path-style", "--path-style=false"}, []string{"--path-style"}},
	} {
		for _, line := range append(sf76Lines(), sf76ReadOnly()) {
			t.Run(tc.name+"/"+line.name, func(t *testing.T) {
				sf76Workdir(t)
				sf76WantRefusal(t, line, line.args("my-fs", tc.extra...), sf76Text("my-fs", true, tc.names...))
			})
		}
	}
}

// TestStoreFlagsAdviceOnTheBucket is E8 of ADR 0076: only a value that can be the
// name of a bucket is repeated after s3://.
func TestStoreFlagsAdviceOnTheBucket(t *testing.T) {
	for _, tc := range []struct {
		spec   string
		advice bool
	}{
		{"my-fs", true},
		{"My_Bucket.1", true},
		{"0a", true},
		{"/srv/strata", false},
		{"./my-fs", false},
		{"../x", false},
		{"my fs", false},
		{"-x", false},
		{".hidden", false},
		{"a/b", false},
		{"file://my-fs", false},
		{"my-f\u00e4s", false},
	} {
		lines := append(sf76Lines(), sf76ReadOnly())
		if filepath.IsAbs(tc.spec) {
			// This path is not one of the test. So only the lines are run that make no
			// directory and serve nothing with a build that does not refuse.
			lines = slices.DeleteFunc(sf76Lines(), func(l sf76Line) bool { return l.name == "check" })
			lines[len(lines)-1].last = nil // create without --no-encryption is refused in any case
		}
		for _, line := range lines {
			t.Run(strconv.QuoteToASCII(tc.spec)+"/"+line.name, func(t *testing.T) {
				sf76Workdir(t)
				sf76WantRefusal(t, line, line.args(tc.spec, "--endpoint", sf76Sound), sf76Text(tc.spec, tc.advice, "--endpoint"))
				sf76WantRefusal(t, line, line.args(tc.spec, "--region", "eu-north-1", "--endpoint", sf76Sound),
					sf76Text(tc.spec, tc.advice, "--endpoint", "--region"))
			})
		}
	}
}

// sf76WantNoSecret requires that neither output holds a part of the endpoints of
// these tests.
func sf76WantNoSecret(t *testing.T, args []string, got flags49Result) {
	t.Helper()
	for _, part := range []string{"secret", "s3.example.net", "ftp:"} {
		if strings.Contains(got.stdout, part) || strings.Contains(got.stderr, part) {
			t.Errorf("strata %q printed %q, a part of the endpoint, want none of it shown (ADR 0076 section 2). Its stderr:\n%s", args, part,
				got.stderr)
		}
	}
}

// TestEndpointIsJudgedOnTheCommandLine is E9 of ADR 0076: the endpoint is refused
// before the credentials are looked at, and no part of it is printed.
func TestEndpointIsJudgedOnTheCommandLine(t *testing.T) {
	// The name of a case is not the endpoint, since the temporary directory of a test
	// is named after the test.
	for _, tc := range []struct{ name, endpoint, text string }{
		{"a user", sf76Secret, sf76User},
		{"no scheme", "s3.example.net:9000", sf76Form},
		{"a path", "https://s3.example.net/b", sf76Form},
		{"another scheme", "ftp://s3.example.net", sf76Form},
	} {
		for _, line := range sf76Lines() {
			t.Run(line.name+"/"+tc.name, func(t *testing.T) {
				sf76Workdir(t)
				args := line.args(sf76S3, "--endpoint", tc.endpoint)
				sf76WantNoSecret(t, args, sf76WantRefusal(t, line, args, tc.text))
			})
		}
	}
}

// TestStoreFlagsAfterTheBucket is the first part of E10 of ADR 0076: a missing and a
// refused --bucket win over both rules. It passes without the rules too.
func TestStoreFlagsAfterTheBucket(t *testing.T) {
	_, prefix := parseBucketSpec("s3://b/p")
	if prefix == nil {
		t.Fatal("setup: parseBucketSpec(\"s3://b/p\") gave no error, want a refusal (ADR 0036 section 1)")
	}
	for _, line := range append(sf76Lines(), sf76ReadOnly()) {
		t.Run(line.name, func(t *testing.T) {
			sf76Workdir(t)
			flags := []string{"--endpoint", sf76Secret, "--region", "eu-north-1"}
			for _, tc := range []struct {
				args []string
				text string
			}{
				{slices.Concat(line.first, flags, line.last), "--bucket is required"},
				{line.args("S3://b", flags...), bs67Text("S3://b")},
				{line.args("s3://b/p", flags...), prefix.Error()},
			} {
				sf76WantNoSecret(t, tc.args, sf76WantRefusal(t, line, tc.args, tc.text))
			}
		})
	}
}

// TestStoreFlagsBeforeEveryOtherCheck is the second part of E10 of ADR 0076: both
// rules win over --read-only with --check, over --chunk-size 1, and in create over
// the case that neither --key-file nor --no-encryption is given.
func TestStoreFlagsBeforeEveryOtherCheck(t *testing.T) {
	for _, line := range []sf76Line{
		{"read-only with check", nil, []string{"--read-only", "--check"}, flags49Hint, false},
		{"check with a small chunk", nil, []string{"--check", "--chunk-size", "1"}, flags49Hint, false},
		{"writable mount with a small chunk", nil, []string{"--chunk-size", "1"}, flags49Hint, false},
		{"create with a small chunk", nil, []string{"--no-encryption", "--chunk-size", "1"}, cr67Hint, true},
		{"create without a choice of encryption", nil, nil, cr67Hint, true},
	} {
		for _, tc := range []struct{ name, spec, endpoint, text string }{
			{"a directory", "my-fs", sf76Sound, sf76Text("my-fs", true, "--endpoint")},
			{"a user", sf76S3, sf76Secret, sf76User},
			{"another form", sf76S3, "s3.example.net:9000", sf76Form},
		} {
			t.Run(line.name+"/"+tc.name, func(t *testing.T) {
				sf76Workdir(t)
				sf76WantRefusal(t, line, line.args(tc.spec, "--endpoint", tc.endpoint), tc.text)
			})
		}
	}
}

// TestDirectoryBeforeEndpoint is the last part of E10 of ADR 0076: with a local
// directory the endpoint is not judged, since it must go anyway.
func TestDirectoryBeforeEndpoint(t *testing.T) {
	for _, line := range append(sf76Lines(), sf76ReadOnly()) {
		for _, tc := range []struct{ name, endpoint string }{
			{"a user", sf76Secret},
			{"no scheme", "s3.example.net:9000"},
		} {
			t.Run(line.name+"/"+tc.name, func(t *testing.T) {
				sf76Workdir(t)
				args := line.args("my-fs", "--endpoint", tc.endpoint)
				sf76WantNoSecret(t, args, sf76WantRefusal(t, line, args, sf76Text("my-fs", true, "--endpoint")))
			})
		}
	}
}

// TestDirectoryBesideTheEnvironment is E11 of ADR 0076: the variables of the
// environment do not count as flags for the store, so each command works on a local
// directory as before. It passes without the rules too.
func TestDirectoryBesideTheEnvironment(t *testing.T) {
	const ref = "ADR 0076 sections 1 and 4"
	for name, value := range map[string]string{
		"AWS_ACCESS_KEY_ID":     "AKIDEXAMPLE",
		"AWS_SECRET_ACCESS_KEY": "not-a-key",
		"AWS_SESSION_TOKEN":     "not-a-token",
		"AWS_REGION":            "eu-north-1",
		"AWS_DEFAULT_REGION":    "eu-north-1",
		"AWS_ENDPOINT_URL":      sf76Sound,
		"AWS_ENDPOINT_URL_S3":   sf76Sound,
	} {
		t.Setenv(name, value)
	}

	dir, keys := cmd46Bucket(t, 7)
	cmd46Want(t, "strata info", cmd46Run(t, "info", dir), 0,
		cmd46Head(dir, 2, 12345, 7, "host/1", keys[0], "ok")+cmd46Tail(1), "")
	cmd46Want(t, "strata snapshots", cmd46Run(t, "snapshots", dir), 0, cmd46Line(7, keys[0], "yes"), "")
	whole, _ := vc46Bucket(t, vc46Base())
	cmd46Want(t, "strata verify", cmd46Run(t, "verify", whole), 0, vc46Intact.line(), "")

	if got := flags49Run(t, "--check", "--bucket", dir); got.status != 0 {
		t.Errorf("strata --check of a local directory = %d, want 0 (%s). Its stderr:\n%s", got.status, ref, got.stderr)
	}

	missing := filepath.Join(t.TempDir(), "missing")
	args := []string{"--read-only", "--bucket", missing}
	got := flags49Run(t, args...)
	if got.status != 1 || !strings.Contains(got.stderr, "--read-only needs an existing directory") {
		t.Errorf("runMain(%q) = %d, want 1 and that the directory must exist (%s). Its stderr:\n%s", args, got.status, ref, got.stderr)
	}
	flags49WantAbsent(t, args, missing)

	made := filepath.Join(t.TempDir(), "bucket")
	created := cr67Run(t, t.Context(), processCreateEnv(), cr67Args(made, "")...)
	cr67WantCreated(t, "strata create", ref, created, cr67Defaults(made, ""))
}
