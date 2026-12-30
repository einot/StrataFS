//go:build unix

package main

// Clean-room tests of the flags of the mount, part K9e of ADR 0069, written without
// reading the implementation, from
// docs/adr/0069-the-new-backend-answers-each-call-from-one-view-and-a-read-waits-while-the-store-is-away.md:
// section 16 (what Open gets), section 17 (the flags, their texts, their refusals and the
// order of those), section 18 (what 0 and large numbers mean), section 23 (the rules on
// --max-dirty and --allow-unconditional-root) and section 25 (the functions).
//
// registerMountFlags, judgeMountFlags and options are called as the mount calls them. The
// fields of mountFlags and mountPlan are not used. The mount itself is in mount_run_test.go.

import (
	"bytes"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"math"
	"os"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"strata/internal/bucketfs"
	"strata/internal/sunrpc"
	"strata/internal/volume"
)

const (
	mt69FlagsRef   = "ADR 0069 section 17, The texts of --help"
	mt69GoneRef    = "ADR 0069 section 17, A flag that moved or went is refused where it stands"
	mt69RefuseRef  = "ADR 0069 section 17, Refusals of the command line"
	mt69OptionsRef = "ADR 0069 section 16, What Open gets; sections 17, 18 and 23"

	mt69NegativeCache    = "--cache -1 is negative: give a size in MiB, or 0 for no cache"
	mt69NoLimit          = "--max-dirty 0 would hold unsaved changes without a limit: give a size in MiB, at least 10"
	mt69NegativeInterval = "--commit-interval -1s is negative: give a positive duration, or 0 for the default"
)

// mt69Parse reads args with the flags of the mount.
func mt69Parse(t *testing.T, args ...string) (mountFlags, error) {
	t.Helper()
	set := flag.NewFlagSet("strata", flag.ContinueOnError)
	given := registerMountFlags(set)
	return given, flags49Parse(t, set, args)
}

// mt69Judge reads and judges args. parseFlags must accept them.
func mt69Judge(t *testing.T, args ...string) (mountPlan, error) {
	t.Helper()
	given, err := mt69Parse(t, args...)
	if err != nil {
		t.Fatalf("parseFlags(%q) = %v, want nil (ADR 0069 section 17)", args, err)
	}
	return judgeMountFlags(given)
}

// mt69Plan is the plan of args, which must be accepted.
func mt69Plan(t *testing.T, args ...string) mountPlan {
	t.Helper()
	plan, err := mt69Judge(t, args...)
	if err != nil {
		t.Fatalf("judgeMountFlags of %q = %v, want nil (ADR 0069 section 17)", args, err)
	}
	return plan
}

// mt69WantUsage requires a usageError with exactly the text, and the hint after it when it
// is printed.
func mt69WantUsage(t *testing.T, what, ref string, err error, text, hint string) {
	t.Helper()
	if err == nil {
		t.Errorf("%s = nil, want the error %q (%s)", what, text, ref)
		return
	}
	if err.Error() != text {
		t.Errorf("%s: the error\n  got  %q\n  want %q\n(%s)", what, err.Error(), text, ref)
	}
	var ue usageError
	if !errors.As(err, &ue) {
		t.Errorf("%s: the error is a %T, want errors.As to find a usageError, so that the status is 2 (%s)", what, err, ref)
	}
	var out bytes.Buffer
	wrong := printError(&out, err, mountName)
	if want := "strata: " + text + "\n" + hint; !wrong || out.String() != want {
		t.Errorf("%s: printError = %v and printed\n  %q\nwant true and\n  %q\n(%s)", what, wrong, out.String(), want, ref)
	}
}

// mt69WantNoUsage requires that the error is no usageError, so that the status is 1 and no
// hint follows.
func mt69WantNoUsage(t *testing.T, what, ref string, err error) {
	t.Helper()
	var ue usageError
	if errors.As(err, &ue) {
		t.Errorf("%s: the error %q is a usageError, want none, since the status is 1 (%s)", what, err, ref)
	}
}

// mt69TwoDirectories makes a path with a ".." in it that leads to base/other/b for the
// system, and to base/b as text. Both exist.
func mt69TwoDirectories(t *testing.T, base string) string {
	t.Helper()
	cr67Mkdir(t, base+"/b")
	cr67Mkdir(t, base+"/other/b")
	cr67Link(t, cr67Mkdir(t, base+"/other/sub"), base+"/link")
	return cr67Dots(t, base+"/link/../b")
}

// mt69Directory is the refusal of a key file whose path ends in a separator.
func mt69Directory(path string) string {
	return "--key-file " + strconv.QuoteToASCII(path) + " names a directory; give the path of a file"
}

// TestMt69Flags is test 1: exactly the flags of ADR 0069 section 17, with the defaults and
// the texts that it pins.
func TestMt69Flags(t *testing.T) {
	set := flag.NewFlagSet("strata", flag.ContinueOnError)
	registerMountFlags(set)
	var names []string
	set.VisitAll(func(f *flag.Flag) { names = append(names, f.Name) })
	want := []string{"bucket", "endpoint", "region", "path-style", "listen", "export", "allow-root", "read-only", "verbose", "version",
		"help", "allow-unconditional-root", "commit-interval", "cache", "max-dirty", "key-file", "async-namespace"}
	slices.Sort(want)
	if !slices.Equal(names, want) {
		t.Errorf("registerMountFlags defines the flags\n  %q\nwant exactly\n  %q\n(%s)", names, want, mt69FlagsRef)
	}

	for _, tc := range []struct{ name, value string }{
		{"listen", "127.0.0.1:20490"},
		{"export", "/"},
		{"region", "us-east-1"},
		{"cache", "256"},
		{"max-dirty", "256"},
		{"commit-interval", "5s"},
		{"key-file", ""},
		{"async-namespace", "false"},
		{"allow-unconditional-root", "false"},
	} {
		if f := set.Lookup(tc.name); f == nil {
			t.Errorf("there is no flag --%s (%s)", tc.name, mt69FlagsRef)
		} else if f.DefValue != tc.value {
			t.Errorf("--%s has the default %q, want %q (%s)", tc.name, f.DefValue, tc.value, mt69FlagsRef)
		}
	}
	for _, tc := range []struct{ name, usage string }{
		{"cache", "size of the block cache in `MiB`; 0 means no cache"},
		{"max-dirty", "the most unsaved changes to hold, in `MiB`, before a call waits for the store; at least 10, and more for chunks above 1 MiB"},
		{"commit-interval", "how often to store changes that no call waits for, as a `DURATION` such as 5s"},
		{"key-file", "the key of an encrypted filesystem: the file at `PATH`, which holds exactly 32 random bytes"},
		{"async-namespace", "answer a call that creates, removes or renames a name, or changes attributes, before the change is in the bucket; " +
			"a crash can then undo it"},
		{"allow-unconditional-root", "if the store answers a conditional write with HTTP 501, write fsinfo without a condition; nothing else may " +
			"then write to the bucket, and a second mount goes undetected. A write that got no reply can still land later, and can put an " +
			"older state back"},
	} {
		if f := set.Lookup(tc.name); f != nil && f.Usage != tc.usage {
			t.Errorf("--%s has the text\n  %q\nwant\n  %q\n(%s)", tc.name, f.Usage, tc.usage, mt69FlagsRef)
		}
	}
}

// TestMt69FlagsThatWent is test 2: a flag that moved or went is refused where it stands,
// whatever its value, with one dash and with two.
func TestMt69FlagsThatWent(t *testing.T) {
	for _, tc := range []struct{ name, text, hint string }{
		{"chunk-size", `--chunk-size is now a flag of "strata admin create"`, ad70Hint},
		{"uid", `--uid is now a flag of "strata admin create"`, ad70Hint},
		{"gid", `--gid is now a flag of "strata admin create"`, ad70Hint},
		{"snapshot-retention", "--snapshot-retention is gone: strata keeps the last 16 states, and no flag changes that", flags49Hint},
		{"verify-chunks", "--verify-chunks is gone: strata checks every block that it fetches", flags49Hint},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, form := range [][]string{
				{"--" + tc.name},
				{"--" + tc.name + "=4"},
				{"--" + tc.name, "4"},
				{"-" + tc.name},
				{"-" + tc.name + "=4"},
			} {
				for _, args := range [][]string{
					form,
					slices.Concat([]string{"--bucket", "B"}, form),
					slices.Concat(form, []string{"--foo"}),
				} {
					_, err := mt69Parse(t, args...)
					mt69WantUsage(t, fmt.Sprintf("parseFlags(%q)", args), mt69GoneRef, err, tc.text, tc.hint)
				}
			}
		})
	}
}

// TestMt69HelpComesBeforeAFlagThatWent is the part of test 2 on --help: it acts where it
// stands (ADR 0049 section 4), so nothing after it is looked at.
func TestMt69HelpComesBeforeAFlagThatWent(t *testing.T) {
	args := []string{"--help", "--chunk-size"}
	if _, err := mt69Parse(t, args...); !errors.Is(err, flag.ErrHelp) {
		t.Errorf("parseFlags(%q) = %v, want flag.ErrHelp (ADR 0049 section 4; %s)", args, err, mt69GoneRef)
	}
}

// TestMt69FlagsThatWentElsewhere is the part of test 2 on other FlagSets: one that defines
// the flag keeps it, and one of another command does not know it.
func TestMt69FlagsThatWentElsewhere(t *testing.T) {
	defines := func() (*flag.FlagSet, *int) {
		set := flag.NewFlagSet("strata", flag.ContinueOnError)
		return set, set.Int("chunk-size", 1024, "chunk size in `KiB`")
	}
	set, size := defines()
	if err := flags49Parse(t, set, []string{"--chunk-size", "4"}); err != nil || *size != 4 {
		t.Errorf("parseFlags of --chunk-size 4, in a set that defines it, = %v and set %d, want nil and 4 (%s)", err, *size, mt69GoneRef)
	}
	set, _ = defines()
	mt69WantUsage(t, "parseFlags of -chunk-size, in a set that defines it", mt69GoneRef, flags49Parse(t, set, []string{"-chunk-size"}),
		"unknown flag -chunk-size; did you mean --chunk-size?", flags49Hint)

	args := []string{"--chunk-size"}
	other := flag.NewFlagSet("strata admin info", flag.ContinueOnError)
	flags49WantRefusal(t, args, flags49Parse(t, other, args), `unknown flag "--chunk-size"`)
}

// TestMt69Refusals is test 3: each refusal of judgeMountFlags alone, with its exact text.
func TestMt69Refusals(t *testing.T) {
	for _, tc := range []struct {
		name string
		// setup returns the arguments and the text.
		setup func(t *testing.T, base string) ([]string, string)
	}{
		{"no bucket", func(*testing.T, string) ([]string, string) {
			return nil, "--bucket is required"
		}},
		{"a negative cache", func(_ *testing.T, base string) ([]string, string) {
			return []string{"--bucket", base + "/b", "--cache", "-1"}, mt69NegativeCache
		}},
		{"no unsaved changes", func(_ *testing.T, base string) ([]string, string) {
			return []string{"--bucket", base + "/b", "--max-dirty", "0"}, mt69NoLimit
		}},
		{"negative unsaved changes", func(_ *testing.T, base string) ([]string, string) {
			return []string{"--bucket", base + "/b", "--max-dirty", "-1"}, strings.Replace(mt69NoLimit, "0", "-1", 1)
		}},
		{"a negative interval", func(_ *testing.T, base string) ([]string, string) {
			return []string{"--bucket", base + "/b", "--commit-interval", "-1s"}, mt69NegativeInterval
		}},
		{"a key file that names a directory", func(_ *testing.T, base string) ([]string, string) {
			return []string{"--bucket", base + "/b", "--key-file", base + "/keys/"}, mt69Directory(base + "/keys/")
		}},
		{"a bucket that is two directories", func(t *testing.T, base string) ([]string, string) {
			bucket := mt69TwoDirectories(t, base)
			return []string{"--bucket", bucket, "--key-file", cr67PutKey(t, base+"/key", "dots")}, cr67TwoDirectories(bucket)
		}},
		{"a bucket that is two directories, without a key file", func(t *testing.T, base string) ([]string, string) {
			bucket := mt69TwoDirectories(t, base)
			return []string{"--bucket", bucket}, cr67TwoDirectories(bucket)
		}},
		{"a key file in the bucket", func(t *testing.T, base string) ([]string, string) {
			key := cr67PutKey(t, cr67Mkdir(t, base+"/b")+"/key", "inside")
			return []string{"--bucket", base + "/b", "--key-file", key}, cr67InBucket(key)
		}},
		{"a key file below the bucket", func(t *testing.T, base string) ([]string, string) {
			key := cr67PutKey(t, cr67Mkdir(t, base+"/b/sub")+"/key", "inside")
			return []string{"--bucket", base + "/b", "--key-file", key}, cr67InBucket(key)
		}},
		{"a link that leads into the bucket", func(t *testing.T, base string) ([]string, string) {
			key := cr67Link(t, cr67PutKey(t, cr67Mkdir(t, base+"/b")+"/key", "inside"), base+"/key")
			return []string{"--bucket", base + "/b", "--key-file", key}, cr67InBucket(key)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			base := t.TempDir()
			args, text := tc.setup(t, base)
			before := cr67Tree(t, base)
			_, err := mt69Judge(t, args...)
			what := fmt.Sprintf("judgeMountFlags of %q", args)
			mt69WantUsage(t, what, mt69RefuseRef, err, text, flags49Hint)
			cr67WantSame(t, what, mt69RefuseRef, base, before)
		})
	}
}

// TestMt69CannotTell is test 4: strata cannot look into the directory of the key file. That
// is no fault of the command line.
func TestMt69CannotTell(t *testing.T) {
	cr67NotRoot(t)
	base := t.TempDir()
	bucket, closed := cr67Mkdir(t, base+"/b"), cr67Mkdir(t, base+"/closed")
	if err := os.Chmod(closed, 0); err != nil {
		t.Fatalf("setup: Chmod: %v", err)
	}
	t.Cleanup(func() {
		if err := os.Chmod(closed, 0o755); err != nil {
			t.Errorf("cleanup: Chmod: %v", err)
		}
	})
	const what = "judgeMountFlags with a key file in a directory of mode 0"
	_, err := mt69Judge(t, "--bucket", bucket, "--key-file", closed+"/key")
	prefix := "strata cannot tell whether --key-file " + strconv.QuoteToASCII(closed+"/key") + " is inside the directory of the bucket: "
	if err == nil || !strings.HasPrefix(err.Error(), prefix) || len(err.Error()) == len(prefix) {
		t.Fatalf("%s = %v, want an error that begins with %q and gives a reason (%s)", what, err, prefix, mt69RefuseRef)
	}
	mt69WantNoUsage(t, what, mt69RefuseRef, err)
}

// TestMt69OrderOfTheRefusals is test 5: of two faults, the one that ADR 0069 section 17 has
// first is reported.
func TestMt69OrderOfTheRefusals(t *testing.T) {
	base := t.TempDir()
	dots := mt69TwoDirectories(t, base)
	bucket, keys := base+"/b", base+"/keys/"
	for _, tc := range []struct {
		name string
		args []string
		text string
	}{
		{"no bucket, --cache", []string{"--cache", "-1"}, "--bucket is required"},
		{"--cache, --max-dirty", []string{"--bucket", bucket, "--max-dirty", "0", "--cache", "-1"}, mt69NegativeCache},
		{"--max-dirty, --commit-interval", []string{"--bucket", bucket, "--commit-interval", "-1s", "--max-dirty", "0"}, mt69NoLimit},
		{"--commit-interval, a directory", []string{"--bucket", bucket, "--key-file", keys, "--commit-interval", "-1s"}, mt69NegativeInterval},
		{"a directory, two directories", []string{"--bucket", dots, "--key-file", keys}, mt69Directory(keys)},
		{"two directories, in that of the text", []string{"--bucket", dots, "--key-file", base + "/b/key"}, cr67TwoDirectories(dots)},
		{"two directories, in that of the system", []string{"--bucket", dots, "--key-file", base + "/other/b/key"}, cr67TwoDirectories(dots)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := mt69Judge(t, tc.args...)
			mt69WantUsage(t, fmt.Sprintf("judgeMountFlags of %q", tc.args), mt69RefuseRef, err, tc.text, flags49Hint)
		})
	}

	t.Run("a flag for the store, --cache", func(t *testing.T) {
		_, alone := mt69Judge(t, "--bucket", bucket, "--region", "x")
		if alone == nil || !strings.Contains(alone.Error(), "--region") {
			t.Fatalf("judgeMountFlags with --region and a local bucket = %v, want a refusal that names --region (ADR 0069 section 17)", alone)
		}
		_, both := mt69Judge(t, "--bucket", bucket, "--cache", "-1", "--region", "x")
		mt69WantUsage(t, "judgeMountFlags with --region, a local bucket and --cache -1", mt69RefuseRef, both, alone.Error(), flags49Hint)
	})
}

// TestMt69Accepted is test 6: what looks like a fault and is none. The judgement makes
// nothing.
func TestMt69Accepted(t *testing.T) {
	base := t.TempDir()
	cr67Mkdir(t, base+"/b")
	cr67Mkdir(t, base+"/real")
	key := cr67PutKey(t, base+"/key", "beside")
	for _, args := range [][]string{
		{"--bucket", cr67Dots(t, base+"/real/../b")}, // one directory for the system and as text
		{"--bucket", base + "/b", "--cache", "0"},
		{"--bucket", base + "/b", "--commit-interval", "0"},
		{"--bucket", base + "/b", "--key-file", key},
	} {
		before := cr67Tree(t, base)
		what := fmt.Sprintf("judgeMountFlags of %q", args)
		if _, err := mt69Judge(t, args...); err != nil {
			t.Errorf("%s = %v, want nil (%s)", what, err, mt69RefuseRef)
		}
		cr67WantSame(t, what, mt69RefuseRef, base, before)
	}
}

// mt69Objects is a bucket that options must hand on and not ask for anything.
type mt69Objects struct {
	volume.Objects
}

// mt69Values is what a command line decides of the options, as text.
func mt69Values(encrypted, readOnly, unconditional, async bool, cache, maxDirty int64, interval time.Duration) string {
	return fmt.Sprintf("Encrypted=%v ReadOnly=%v AllowUnconditional=%v AsyncNamespace=%v CacheBytes=%d MaxDirty=%d Interval=%v",
		encrypted, readOnly, unconditional, async, cache, maxDirty, interval)
}

// mt69WantValues requires these values in the options.
func mt69WantValues(t *testing.T, args []string, o bucketfs.Options, want string) {
	t.Helper()
	got := mt69Values(o.Encrypted, o.ReadOnly, o.AllowUnconditional, o.AsyncNamespace, o.CacheBytes, o.MaxDirty, o.Interval)
	if got != want {
		t.Errorf("the options of %q have\n  %s\nwant\n  %s\n(%s)", args, got, want, mt69OptionsRef)
	}
}

// TestMt69Options is test 7: what each flag gives bucketfs.Open.
func TestMt69Options(t *testing.T) {
	const mib256 = 268435456
	base := t.TempDir()
	keyPath := cr67PutKey(t, base+"/key", "options")
	for _, tc := range []struct {
		extra []string
		want  string
	}{
		{nil, mt69Values(false, false, false, false, mib256, mib256, 5*time.Second)},
		{[]string{"--read-only"}, mt69Values(false, true, false, false, mib256, mib256, 5*time.Second)},
		{[]string{"--allow-unconditional-root"}, mt69Values(false, false, true, false, mib256, mib256, 5*time.Second)},
		{[]string{"--async-namespace"}, mt69Values(false, false, false, true, mib256, mib256, 5*time.Second)},
		{[]string{"--key-file", keyPath}, mt69Values(true, false, false, false, mib256, mib256, 5*time.Second)},
		{[]string{"--cache", "0"}, mt69Values(false, false, false, false, 0, mib256, 5*time.Second)},
		{[]string{"--commit-interval", "0"}, mt69Values(false, false, false, false, mib256, mib256, 0)},
		{[]string{"--commit-interval", "7s"}, mt69Values(false, false, false, false, mib256, mib256, 7*time.Second)},
	} {
		args := append([]string{"--bucket", base + "/b"}, tc.extra...)
		plan := mt69Plan(t, args...)
		mt69WantValues(t, args, plan.options(&mt69Objects{}, nil, slog.New(slog.DiscardHandler)), tc.want)
	}
}

// TestMt69OptionsHandOn is the part of test 7 on what comes from no flag.
func TestMt69OptionsHandOn(t *testing.T) {
	base := t.TempDir()
	plan := mt69Plan(t, "--bucket", base+"/b", "--key-file", cr67PutKey(t, base+"/key", "options"))
	objects, key, log := &mt69Objects{}, cr67SealKey(t, cr67KeyOf("options")), slog.New(slog.DiscardHandler)
	o := plan.options(objects, key, log)
	if o.Objects != volume.Objects(objects) || o.Key != key || o.Log != log {
		t.Errorf("options does not hand on the bucket, the key and the logger that it was given (%s)", mt69OptionsRef)
	}
	if o.Clock != nil {
		t.Errorf("Clock is %v, want nil (%s)", o.Clock, mt69OptionsRef)
	}
	if want := createLabel(); o.Label != want {
		t.Errorf("Label is %q, want %q, as strata admin create makes it (%s)", o.Label, want, mt69OptionsRef)
	}
	if reflect.ValueOf(o.TakePermit).Pointer() != reflect.ValueOf(sunrpc.TakePermit).Pointer() {
		t.Errorf("TakePermit is not sunrpc.TakePermit (%s)", mt69OptionsRef)
	}
	if reflect.ValueOf(o.ReturnPermit).Pointer() != reflect.ValueOf(sunrpc.ReturnPermit).Pointer() {
		t.Errorf("ReturnPermit is not sunrpc.ReturnPermit (%s)", mt69OptionsRef)
	}
}

// TestMt69LargeSizes is the part of test 7 on sizes whose bytes no int64 can hold: they
// count as the largest one, and nothing wraps (ADR 0008).
func TestMt69LargeSizes(t *testing.T) {
	if strconv.IntSize == 32 {
		t.Skip("an int of 32 bits holds none of these numbers")
	}
	bucket := t.TempDir() + "/b"
	for _, tc := range []struct {
		given string
		want  int64
	}{
		{"8796093022207", 9223372036853727232},
		{"8796093022208", math.MaxInt64},
		{"9223372036854775807", math.MaxInt64},
	} {
		args := []string{"--bucket", bucket, "--cache", tc.given, "--max-dirty", tc.given}
		plan := mt69Plan(t, args...)
		mt69WantValues(t, args, plan.options(&mt69Objects{}, nil, slog.New(slog.DiscardHandler)),
			mt69Values(false, false, false, false, tc.want, tc.want, 5*time.Second))
	}
}
