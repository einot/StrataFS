package main

// Tests of a run: docs/strata-measure.md §4, §5 and §8.1.

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"reflect"
	"regexp"
	"runtime"
	"strings"
	"testing"

	"strata/internal/store"
)

// headerPattern matches §8.1's header for args of -b s3://b and the given endpoint,
// region and path style, each as the header shows it. Its first group is the run's id.
func headerPattern(endpoint, region string, pathStyle bool) string {
	return `^strata-measure: run ([0-9]{8}T[0-9]{6}Z-[0-9a-f]{8})\n` +
		regexp.QuoteMeta(fmt.Sprintf("bucket=\"b\" endpoint=%s region=%s path-style=%t\n", endpoint, region, pathStyle)) +
		regexp.QuoteMeta(fmt.Sprintf("go=%s os=%s/%s cpus=%d commit=", runtime.Version(), runtime.GOOS, runtime.GOARCH, runtime.GOMAXPROCS(0))) +
		`(?:unknown|[0-9a-f]+(?:\+modified)?)\n`
}

const (
	testEarlierNote = "note: the bucket holds objects of earlier runs; they stay\n"
	testLastLine    = `\n\ndone in (?:[0-9]+m)?[0-9]+s\n$`
)

// §4 and §8.1: a run that succeeds, from the header to the last line.
func TestRunSucceeds(t *testing.T) {
	res := testRun{args: []string{"-b", "s3://b"}}.do(t)
	got := checkRan(t, res)
	want := store.S3Config{Bucket: "b", Region: "us-east-1", Creds: store.Credentials{
		AccessKeyID: "test-id", SecretAccessKey: "test-secret", SessionToken: "test-token"}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("open got %+v, want %+v", got, want)
	}

	pattern := regexp.MustCompile(headerPattern(`""`, `"us-east-1"`, false) + `\nlatency: 2 requests each`)
	match := pattern.FindStringSubmatch(res.stdout)
	if match == nil {
		t.Fatalf("standard output does not match %s:\n%s", pattern, res.stdout)
	}
	puts := res.store.keys("Put")
	if len(puts) == 0 {
		t.Error("the run made no Put")
	}
	for _, key := range puts {
		if !strings.HasPrefix(key, "strata-measure/"+match[1]+"/") {
			t.Errorf("a Put of key %q, which is not under the run %s", key, match[1])
		}
	}
	for _, text := range []string{"\no4: ", "\n\nthroughput: "} {
		if !strings.Contains(res.stdout, text) {
			t.Errorf("standard output lacks %q:\n%s", text, res.stdout)
		}
	}
	if !regexp.MustCompile(testLastLine).MatchString(res.stdout) {
		t.Errorf("standard output does not end with the last line:\n%s", res.stdout)
	}
}

// §4 and §8.1: every flag reaches open and the header, which quotes what is not ASCII.
func TestRunPassesTheFlagsOn(t *testing.T) {
	res := testRun{args: []string{"-b", "s3://b", "-e", "http://127.0.0.1:9000", "--region", "r\u0162",
		"--path-style", "--probe=throughput"}}.do(t)
	got := checkRan(t, res)
	want := store.S3Config{Endpoint: "http://127.0.0.1:9000", Bucket: "b", Region: "r\u0162", PathStyle: true,
		Creds: store.Credentials{AccessKeyID: "test-id", SecretAccessKey: "test-secret", SessionToken: "test-token"}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("open got %+v, want %+v", got, want)
	}
	pattern := headerPattern(`"http://127.0.0.1:9000"`, `"r\u0162"`, true) + `\nthroughput: `
	if !regexp.MustCompile(pattern).MatchString(res.stdout) {
		t.Errorf("standard output does not match %s:\n%s", pattern, res.stdout)
	}
}

// §8.1: the note on earlier runs is the line after the header.
func TestRunNotesEarlierRuns(t *testing.T) {
	st := newTestStore("strata-measure/20200101T000000Z-00000000/latency/4096/0")
	res := testRun{args: []string{"-b", "s3://b"}, store: st}.do(t)
	checkRan(t, res)
	pattern := headerPattern(`""`, `"us-east-1"`, false) + testEarlierNote + `\nlatency: `
	if !regexp.MustCompile(pattern).MatchString(res.stdout) {
		t.Errorf("standard output does not match %s:\n%s", pattern, res.stdout)
	}
}

// §3.6 and §4: a failed request is counted, and the run still succeeds.
func TestRunWithFailedRequests(t *testing.T) {
	st := newTestStore()
	st.hook = func(c testCall) error {
		if c.method == "Get" {
			return errors.New("denied\x1b[31m")
		}
		return nil
	}
	res := testRun{args: []string{"-b", "s3://b"}, store: st}.do(t)
	checkRan(t, res)
	for _, want := range []string{
		`  error op=get size=4KiB count=2 first="denied\x1b[31m"` + "\n",
		`  error op=get size=4KiB parallel=1 count=4 first="denied\x1b[31m"` + "\n",
		"o4: cannot judge: no successful get at 4KiB and 64KiB\n",
	} {
		if !strings.Contains(res.stdout, want) {
			t.Errorf("standard output lacks %q:\n%s", want, res.stdout)
		}
	}
	if !regexp.MustCompile(testLastLine).MatchString(res.stdout) {
		t.Errorf("standard output does not end with the last line:\n%s", res.stdout)
	}
}

// §4, step 4: without both keys, nothing is opened. The session token is optional.
func TestRunCredentials(t *testing.T) {
	const id, secret = "AWS_ACCESS_KEY_ID", "AWS_SECRET_ACCESS_KEY"
	for name, env := range map[string]map[string]string{
		"none":      {},
		"no id":     {secret: "s"},
		"no secret": {id: "i"},
	} {
		t.Run(name, func(t *testing.T) {
			res := testRun{args: []string{"-b", "s3://b"}, env: env}.do(t)
			checkFailed(t, res, "AWS_ACCESS_KEY_ID and AWS_SECRET_ACCESS_KEY must be set")
			if res.stdout != "" || len(res.opened) != 0 {
				t.Errorf("standard output %q and %d calls of open, want neither", res.stdout, len(res.opened))
			}
		})
	}
	t.Run("no token", func(t *testing.T) {
		res := testRun{args: []string{"-b", "s3://b"}, env: map[string]string{id: "i", secret: "s"}}.do(t)
		want := store.Credentials{AccessKeyID: "i", SecretAccessKey: "s"}
		if got := checkRan(t, res).Creds; got != want {
			t.Errorf("open got the credentials %+v, want %+v", got, want)
		}
	})
}

// §4, steps 5 and 6: what fails before the header leaves standard output empty.
func TestRunFailsBeforeTheHeader(t *testing.T) {
	failingList := newTestStore()
	failingList.hook = func(c testCall) error {
		if c.method == "List" {
			return errors.New("denied\u009b")
		}
		return nil
	}
	const own = "strata-measure/20200101T000000Z-00000000/latency/4096/0"
	const after = `, which is not under strata-measure/; use a bucket made for strata-measure`
	for _, tc := range []struct {
		name string
		run  testRun
		text string
	}{
		{"open fails", testRun{openErr: errors.New("no route\x1b[31m\nhost")}, `no route\x1b[31m\nhost`},
		{"a foreign key first", testRun{store: newTestStore("a\nb", own)}, `the bucket holds "a\nb"` + after},
		{"a foreign key last", testRun{store: newTestStore(own, "zzz")}, `the bucket holds "zzz"` + after},
		{"List fails", testRun{store: failingList}, `listing the bucket: denied\u009b`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tc.run.args = []string{"-b", "s3://b"}
			res := tc.run.do(t)
			checkFailed(t, res, tc.text)
			if res.stdout != "" {
				t.Errorf("standard output holds %q, want nothing", res.stdout)
			}
			if len(res.opened) != 1 {
				t.Errorf("open was called %d times, want once", len(res.opened))
			}
			if puts := res.store.keys("Put"); len(puts) != 0 {
				t.Errorf("the run made %d Puts", len(puts))
			}
		})
	}
}

// testFailWriter fails the write with which its text would come to hold trigger, and every
// write after it.
type testFailWriter struct {
	trigger string
	err     error
	failed  bool
	text    bytes.Buffer
}

func (w *testFailWriter) Write(p []byte) (int, error) {
	if w.failed || strings.Contains(w.text.String()+string(p), w.trigger) {
		w.failed = true
		return 0, w.err
	}
	return w.text.Write(p)
}

// §3.6 and §4: standard output that fails, in the header, in Run, and in the last line.
func TestRunOutputFails(t *testing.T) {
	for _, trigger := range []string{"strata-measure: run", "commit=", "latency: ", "o4: ", "throughput: ", "done in "} {
		t.Run(trigger, func(t *testing.T) {
			w := &testFailWriter{trigger: trigger, err: errors.New("the output failed")}
			res := testRun{args: []string{"-b", "s3://b"}, out: w}.do(t)
			if res.status != 1 {
				t.Errorf("status %d, want 1", res.status)
			}
			if !strings.HasPrefix(res.stderr, "strata-measure: ") || !strings.HasSuffix(res.stderr, "the output failed\n") ||
				strings.Count(res.stderr, "\n") != 1 {
				t.Errorf("standard error %q, want one line with the error of the output", res.stderr)
			}
			if !w.failed {
				t.Errorf("nothing wrote %q", trigger)
			}
			if puts := res.store.keys("Put"); strings.HasPrefix(trigger, "strata") && len(puts) != 0 {
				t.Errorf("the run made %d Puts after its header failed", len(puts))
			}
		})
	}
}

// §4, step 2: a help text that cannot be written is a failure, and still opens nothing.
func TestHelpOutputFails(t *testing.T) {
	for _, arg := range []string{"--help", "-h"} {
		t.Run(arg, func(t *testing.T) {
			// Every text holds the empty trigger, so every Write fails.
			w := &testFailWriter{trigger: "", err: errors.New("disk full")}
			res := testRun{args: []string{arg}, out: w}.do(t)
			checkFailed(t, res, "disk full")
			if len(res.opened) != 0 {
				t.Errorf("open was called with %+v", res.opened)
			}
		})
	}
}

// §5: no output holds a value of the three variables.
func TestRunNeverPrintsCredentials(t *testing.T) {
	env := map[string]string{
		"AWS_ACCESS_KEY_ID":     "SENTINEL-ID",
		"AWS_SECRET_ACCESS_KEY": "SENTINEL-SECRET",
		"AWS_SESSION_TOKEN":     "SENTINEL-TOKEN",
	}
	failing := func(method string) *testStore {
		st := newTestStore()
		st.hook = func(c testCall) error {
			if c.method == method {
				return errors.New("denied")
			}
			return nil
		}
		return st
	}
	bucket := []string{"-b", "s3://b"}
	for _, tc := range []struct {
		name   string
		run    testRun
		status int
		text   string // that the output must hold
	}{
		{"a full run", testRun{args: bucket}, 0, "\ndone in "},
		{"failed requests", testRun{args: bucket, store: failing("Put")}, 0, `first="denied"`},
		{"a refused bucket", testRun{args: bucket, store: newTestStore("zzz")}, 1, `the bucket holds "zzz"`},
		{"a List error", testRun{args: bucket, store: failing("List")}, 1, "listing the bucket: denied"},
		{"an open error", testRun{args: bucket, openErr: errors.New("no route")}, 1, "no route"},
		{"a usage error", testRun{args: []string{"--foo"}}, 2, `unknown flag "--foo"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tc.run.env = env
			res := tc.run.do(t)
			output := res.stdout + res.stderr
			if res.status != tc.status || !strings.Contains(output, tc.text) {
				t.Errorf("status %d, output\n%s\nwant %d and %q", res.status, output, tc.status, tc.text)
			}
			if strings.Contains(output, "SENTINEL") {
				t.Errorf("the output holds a credential:\n%s", output)
			}
		})
	}
}

// §4, step 10: a run that is interrupted.
func TestRunInterrupted(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	st := newTestStore()
	st.hook = func(c testCall) error {
		if c.method == "Put" {
			cancel()
			return context.Canceled
		}
		return nil
	}
	res := testRun{args: []string{"-b", "s3://b"}, store: st, ctx: ctx}.do(t)
	checkFailed(t, res, "interrupted: the objects written so far stay in the bucket")
	if strings.Contains(res.stdout, "done in") {
		t.Errorf("an interrupted run says that it is done:\n%s", res.stdout)
	}
	if n := len(st.calls); n == 0 || st.calls[n-1].method != "Put" || len(st.keys("Put")) != 1 {
		t.Errorf("calls %+v, want the one Put to be the last", st.calls)
	}
}
