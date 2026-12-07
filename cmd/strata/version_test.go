package main

// Clean-room tests for cmd/strata's report of the build that made it, written
// from docs/adr/0035-the-binary-names-the-build-that-made-it.md: §1
// (readBuild and currentBuild), §2 (build.String, the -version line), §4
// (logBuild, the startup record) and §6 (the test surface).
//
// run() is not tested here: it uses the global flag.CommandLine and cannot be
// called twice in one process. Its wiring (ADR 0035 §3 and the run half of §4)
// is left to review and to a run of the binary, as §6 says.

import (
	"bytes"
	"context"
	"log/slog"
	"runtime"
	"runtime/debug"
	"strconv"
	"strings"
	"testing"
)

// testRevision is a 40-hex-digit commit, as vcs.revision holds for git.
const testRevision = "0123456789abcdef0123456789abcdef01234567"

// testDevelGo is a development toolchain's runtime.Version(), which holds
// spaces (ADR 0035 §2, fourth example).
const testDevelGo = "devel go1.28-0123abcd Mon Dec 7 10:00:00 2026 +0000"

// cleanBuildInfo returns the BuildInfo of a clean build of v0.1.0, with the
// settings Go writes for it (ADR 0035 §1, Context).
func cleanBuildInfo() *debug.BuildInfo {
	return &debug.BuildInfo{
		GoVersion: "go1.27.1",
		Path:      "strata/cmd/strata",
		Main:      debug.Module{Path: "strata", Version: "v0.1.0"},
		Settings: []debug.BuildSetting{
			{Key: "vcs", Value: "git"},
			{Key: "vcs.revision", Value: testRevision},
			{Key: "vcs.time", Value: "2026-12-07T10:00:00Z"},
			{Key: "vcs.modified", Value: "false"},
		},
	}
}

// withVersion returns cleanBuildInfo with Main.Version replaced.
func withVersion(version string) *debug.BuildInfo {
	info := cleanBuildInfo()
	info.Main.Version = version
	return info
}

// withModified returns cleanBuildInfo with Main.Version replaced and the
// vcs.modified setting given the value modified, or removed when present is
// false. Every key still appears at most once (ADR 0035 §1, §6).
func withModified(version, modified string, present bool) *debug.BuildInfo {
	info := withVersion(version)
	var settings []debug.BuildSetting
	for _, s := range info.Settings {
		if s.Key == "vcs.modified" {
			continue
		}
		settings = append(settings, s)
	}
	if present {
		settings = append(settings, debug.BuildSetting{Key: "vcs.modified", Value: modified})
	}
	info.Settings = settings
	return info
}

// TestReadBuild pins ADR 0035 §1's table and the bullets under it, as §6 lists
// them: verbatim version and commit, three-valued dirty taken only from
// vcs.modified, info.GoVersion winning over the argument, unknown for every
// missing or empty value, and no field ever empty.
func TestReadBuild(t *testing.T) {
	type testCase struct {
		name      string
		reason    string
		info      *debug.BuildInfo
		goVersion string
		want      build
	}

	revisionEmpty := cleanBuildInfo()
	for i := range revisionEmpty.Settings {
		if revisionEmpty.Settings[i].Key == "vcs.revision" {
			revisionEmpty.Settings[i].Value = ""
		}
	}

	goVersionEmpty := cleanBuildInfo()
	goVersionEmpty.GoVersion = ""

	reordered := cleanBuildInfo()
	reordered.Settings = []debug.BuildSetting{
		{Key: "GOOS", Value: "darwin"},
		{Key: "vcs.modified", Value: "false"},
		{Key: "-buildmode", Value: "exe"},
		{Key: "vcs.time", Value: "2026-12-07T10:00:00Z"},
		{Key: "CGO_ENABLED", Value: "0"},
		{Key: "vcs.revision", Value: testRevision},
		{Key: "GOARCH", Value: "arm64"},
		{Key: "vcs", Value: "git"},
	}

	develNoSettings := &debug.BuildInfo{
		GoVersion: "go1.27.1",
		Path:      "strata/cmd/strata",
		Main:      debug.Module{Path: "strata", Version: "(devel)"},
	}

	clean := build{version: "v0.1.0", commit: testRevision, dirty: "false", goVersion: "go1.27.1"}

	cases := []testCase{
		{
			name:      "nil info",
			reason:    "ADR 0035 §1: a nil info gives unknown for version, commit and dirty, and the goVersion argument",
			info:      nil,
			goVersion: "go1.27.1",
			want:      build{version: "unknown", commit: "unknown", dirty: "unknown", goVersion: "go1.27.1"},
		},
		{
			name:      "nil info, empty goVersion",
			reason:    "ADR 0035 §1: with info nil and the goVersion argument empty, every field is unknown",
			info:      nil,
			goVersion: "",
			want:      build{version: "unknown", commit: "unknown", dirty: "unknown", goVersion: "unknown"},
		},
		{
			name:      "clean build",
			reason:    "ADR 0035 §1: version and commit verbatim, vcs.modified=false gives false, and a non-empty info.GoVersion wins over the argument",
			info:      cleanBuildInfo(),
			goVersion: "go9.9.9",
			want:      clean,
		},
		{
			name:      "dirty build",
			reason:    "ADR 0035 §1: a +dirty suffix stays on the version, and vcs.modified=true gives true",
			info:      withModified("v0.1.0+dirty", "true", true),
			goVersion: "go9.9.9",
			want:      build{version: "v0.1.0+dirty", commit: testRevision, dirty: "true", goVersion: "go1.27.1"},
		},
		{
			name:      "modified true, version (devel)",
			reason:    "ADR 0035 §1: dirty comes only from vcs.modified, and the version is never changed to agree with it",
			info:      withModified("(devel)", "true", true),
			goVersion: "go9.9.9",
			want:      build{version: "(devel)", commit: testRevision, dirty: "true", goVersion: "go1.27.1"},
		},
		{
			name:      "modified false, version +dirty",
			reason:    "ADR 0035 §1: dirty is never inferred from a +dirty suffix, and the suffix stays on the version",
			info:      withModified("v0.1.0+dirty", "false", true),
			goVersion: "go9.9.9",
			want:      build{version: "v0.1.0+dirty", commit: testRevision, dirty: "false", goVersion: "go1.27.1"},
		},
		{
			name:      "(devel) with no settings",
			reason:    "ADR 0035 §1: (devel) is reported verbatim; absent vcs.revision and vcs.modified give unknown",
			info:      develNoSettings,
			goVersion: "go9.9.9",
			want:      build{version: "(devel)", commit: "unknown", dirty: "unknown", goVersion: "go1.27.1"},
		},
		{
			name:      "empty Main.Version",
			reason:    "ADR 0035 §1: an empty info.Main.Version gives unknown",
			info:      withVersion(""),
			goVersion: "go9.9.9",
			want:      build{version: "unknown", commit: testRevision, dirty: "false", goVersion: "go1.27.1"},
		},
		{
			name:      "vcs.revision present but empty",
			reason:    "ADR 0035 §1: a setting present with an empty value counts as missing, so commit is unknown",
			info:      revisionEmpty,
			goVersion: "go9.9.9",
			want:      build{version: "v0.1.0", commit: "unknown", dirty: "false", goVersion: "go1.27.1"},
		},
		{
			name:      "vcs.modified TRUE",
			reason:    "ADR 0035 §1: only exactly true or false counts; TRUE gives unknown",
			info:      withModified("v0.1.0", "TRUE", true),
			goVersion: "go9.9.9",
			want:      build{version: "v0.1.0", commit: testRevision, dirty: "unknown", goVersion: "go1.27.1"},
		},
		{
			name:      "vcs.modified yes",
			reason:    "ADR 0035 §1: only exactly true or false counts; yes gives unknown",
			info:      withModified("v0.1.0", "yes", true),
			goVersion: "go9.9.9",
			want:      build{version: "v0.1.0", commit: testRevision, dirty: "unknown", goVersion: "go1.27.1"},
		},
		{
			name:      "vcs.modified 1",
			reason:    "ADR 0035 §1: only exactly true or false counts; 1 gives unknown",
			info:      withModified("v0.1.0", "1", true),
			goVersion: "go9.9.9",
			want:      build{version: "v0.1.0", commit: testRevision, dirty: "unknown", goVersion: "go1.27.1"},
		},
		{
			name:      "vcs.modified empty",
			reason:    "ADR 0035 §1: an empty vcs.modified gives unknown",
			info:      withModified("v0.1.0", "", true),
			goVersion: "go9.9.9",
			want:      build{version: "v0.1.0", commit: testRevision, dirty: "unknown", goVersion: "go1.27.1"},
		},
		{
			name:      "vcs.modified absent",
			reason:    "ADR 0035 §1: an absent vcs.modified gives unknown",
			info:      withModified("v0.1.0", "", false),
			goVersion: "go9.9.9",
			want:      build{version: "v0.1.0", commit: testRevision, dirty: "unknown", goVersion: "go1.27.1"},
		},
		{
			name:      "empty info.GoVersion",
			reason:    "ADR 0035 §1: an empty info.GoVersion falls back to the goVersion argument",
			info:      goVersionEmpty,
			goVersion: "go1.27.1",
			want:      clean,
		},
		{
			name:      "empty info.GoVersion and argument",
			reason:    "ADR 0035 §1: goVersion is unknown when info.GoVersion and the argument are both empty",
			info:      goVersionEmpty,
			goVersion: "",
			want:      build{version: "v0.1.0", commit: testRevision, dirty: "false", goVersion: "unknown"},
		},
		{
			name:      "settings reordered, unrelated keys mixed in",
			reason:    "ADR 0035 §1: settings other than vcs.revision and vcs.modified are ignored, in whatever order they come",
			info:      reordered,
			goVersion: "go9.9.9",
			want:      clean,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := readBuild(tc.info, tc.goVersion)
			if got != tc.want {
				t.Errorf("readBuild = %#v, want %#v (%s)", got, tc.want, tc.reason)
			}
			for _, f := range []struct{ name, value string }{
				{"version", got.version},
				{"commit", got.commit},
				{"dirty", got.dirty},
				{"goVersion", got.goVersion},
			} {
				if f.value == "" {
					t.Errorf("readBuild: field %s is empty; every field it returns is non-empty (ADR 0035 §1)", f.name)
				}
			}
		})
	}
}

// TestBuildString pins ADR 0035 §2: the line is "strata version=V commit=C
// dirty=D go=G", single spaces, no trailing space or newline; a value whose
// bytes are all in 0x21..0x7E and none of them '"' or '=' is written as is,
// and any other value, the empty string included, as strconv.Quote writes it.
// Expected lines are written out literally, or with strconv.Quote for a
// quoted value; the rule is not reimplemented here.
func TestBuildString(t *testing.T) {
	type testCase struct {
		name   string
		reason string
		b      build
		want   string
	}

	cases := []testCase{
		{
			name:   "first example",
			reason: "ADR 0035 §2, first example, exact",
			b:      build{version: "v0.1.0", commit: testRevision, dirty: "false", goVersion: "go1.27.1"},
			want:   "strata version=v0.1.0 commit=0123456789abcdef0123456789abcdef01234567 dirty=false go=go1.27.1",
		},
		{
			name:   "third example",
			reason: "ADR 0035 §2, third example, exact; (devel) needs no quoting",
			b:      build{version: "(devel)", commit: "unknown", dirty: "unknown", goVersion: "go1.27.1"},
			want:   "strata version=(devel) commit=unknown dirty=unknown go=go1.27.1",
		},
		{
			name:   "development toolchain",
			reason: "ADR 0035 §2, fourth example: a value with spaces is written as strconv.Quote writes it",
			b:      build{version: "(devel)", commit: "unknown", dirty: "unknown", goVersion: testDevelGo},
			want:   "strata version=(devel) commit=unknown dirty=unknown go=" + strconv.Quote(testDevelGo),
		},
		{
			name:   "space in version",
			reason: "ADR 0035 §2: a value containing a space is quoted",
			b:      build{version: "v0.1.0 rc", commit: testRevision, dirty: "false", goVersion: "go1.27.1"},
			want:   "strata version=" + strconv.Quote("v0.1.0 rc") + " commit=" + testRevision + " dirty=false go=go1.27.1",
		},
		{
			name:   "equals sign in version",
			reason: "ADR 0035 §2: a value containing = is quoted",
			b:      build{version: "v=1", commit: testRevision, dirty: "false", goVersion: "go1.27.1"},
			want:   "strata version=" + strconv.Quote("v=1") + " commit=" + testRevision + " dirty=false go=go1.27.1",
		},
		{
			name:   "double quote in commit",
			reason: "ADR 0035 §2: a value containing \" is quoted",
			b:      build{version: "v0.1.0", commit: `abc"def`, dirty: "false", goVersion: "go1.27.1"},
			want:   "strata version=v0.1.0 commit=" + strconv.Quote(`abc"def`) + " dirty=false go=go1.27.1",
		},
		{
			name:   "tab in dirty",
			reason: "ADR 0035 §2: a value containing a tab is quoted",
			b:      build{version: "v0.1.0", commit: testRevision, dirty: "a\tb", goVersion: "go1.27.1"},
			want:   "strata version=v0.1.0 commit=" + testRevision + " dirty=" + strconv.Quote("a\tb") + " go=go1.27.1",
		},
		{
			name:   "0x7F in goVersion",
			reason: "ADR 0035 §2: a value containing the byte 0x7F is quoted",
			b:      build{version: "v0.1.0", commit: testRevision, dirty: "false", goVersion: "go\x7f1"},
			want:   "strata version=v0.1.0 commit=" + testRevision + " dirty=false go=" + strconv.Quote("go\x7f1"),
		},
		{
			name:   "non-ASCII in version",
			reason: "ADR 0035 §2: a value containing a byte above 0x7E is quoted",
			b:      build{version: "v0.1.0-f\u00fcr", commit: testRevision, dirty: "false", goVersion: "go1.27.1"},
			want:   "strata version=" + strconv.Quote("v0.1.0-f\u00fcr") + " commit=" + testRevision + " dirty=false go=go1.27.1",
		},
		{
			name:   "empty version",
			reason: "ADR 0035 §2: the empty string is written as strconv.Quote writes it",
			b:      build{version: "", commit: testRevision, dirty: "false", goVersion: "go1.27.1"},
			want:   `strata version="" commit=` + testRevision + " dirty=false go=go1.27.1",
		},
		{
			name:   "empty commit",
			reason: "ADR 0035 §2: the empty string is written as strconv.Quote writes it",
			b:      build{version: "v0.1.0", commit: "", dirty: "false", goVersion: "go1.27.1"},
			want:   `strata version=v0.1.0 commit="" dirty=false go=go1.27.1`,
		},
		{
			name:   "empty dirty",
			reason: "ADR 0035 §2: the empty string is written as strconv.Quote writes it",
			b:      build{version: "v0.1.0", commit: testRevision, dirty: "", goVersion: "go1.27.1"},
			want:   "strata version=v0.1.0 commit=" + testRevision + ` dirty="" go=go1.27.1`,
		},
		{
			name:   "empty goVersion",
			reason: "ADR 0035 §2: the empty string is written as strconv.Quote writes it",
			b:      build{version: "v0.1.0", commit: testRevision, dirty: "false", goVersion: ""},
			want:   "strata version=v0.1.0 commit=" + testRevision + ` dirty=false go=""`,
		},
		{
			name:   "+dirty unquoted",
			reason: "ADR 0035 §2: +dirty needs no quoting",
			b:      build{version: "v0.1.0+dirty", commit: testRevision, dirty: "true", goVersion: "go1.27.1"},
			want:   "strata version=v0.1.0+dirty commit=0123456789abcdef0123456789abcdef01234567 dirty=true go=go1.27.1",
		},
		{
			name:   "backslash, slash and colon unquoted",
			reason: `ADR 0035 §2: \, / and : need no quoting`,
			b:      build{version: `C:\src/strata`, commit: "a-b.c", dirty: "unknown", goVersion: "go1.27.1"},
			want:   `strata version=C:\src/strata commit=a-b.c dirty=unknown go=go1.27.1`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := tc.b.String()
			if got != tc.want {
				t.Errorf("String() = %q, want %q (%s)", got, tc.want, tc.reason)
			}
			if strings.HasSuffix(got, "\n") || strings.HasSuffix(got, " ") {
				t.Errorf("String() = %q ends with a newline or space; the line has neither (ADR 0035 §2)", got)
			}
		})
	}
}

// capturedLog is the state a captureHandler and every handler derived from it
// share.
type capturedLog struct {
	records  []slog.Record
	preAttrs []slog.Attr
	groups   []string
}

// captureHandler is a slog.Handler that keeps every record it is given.
type captureHandler struct {
	log *capturedLog
}

func (h captureHandler) Enabled(context.Context, slog.Level) bool { return true }

func (h captureHandler) Handle(_ context.Context, r slog.Record) error {
	h.log.records = append(h.log.records, r.Clone())
	return nil
}

func (h captureHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	h.log.preAttrs = append(h.log.preAttrs, attrs...)
	return h
}

func (h captureHandler) WithGroup(name string) slog.Handler {
	h.log.groups = append(h.log.groups, name)
	return h
}

// TestLogBuildRecord pins ADR 0035 §4: logBuild logs exactly one record, at
// slog.LevelInfo, with the message "starting" and exactly four string
// attributes, in the order version, commit, dirty, go, whose values are the
// build's fields.
func TestLogBuildRecord(t *testing.T) {
	b := build{version: "v0.1.0+dirty", commit: testRevision, dirty: "true", goVersion: testDevelGo}
	captured := &capturedLog{}
	logBuild(slog.New(captureHandler{log: captured}), b)

	if len(captured.preAttrs) != 0 || len(captured.groups) != 0 {
		t.Errorf("logBuild attached attrs %v or groups %v to the logger; the four attributes belong on the record (ADR 0035 §4)",
			captured.preAttrs, captured.groups)
	}
	if len(captured.records) != 1 {
		t.Fatalf("logBuild logged %d records, want exactly 1 (ADR 0035 §4)", len(captured.records))
	}
	r := captured.records[0]
	if r.Level != slog.LevelInfo {
		t.Errorf("record level = %v, want %v (ADR 0035 §4)", r.Level, slog.LevelInfo)
	}
	if r.Message != "starting" {
		t.Errorf("record message = %q, want %q (ADR 0035 §4)", r.Message, "starting")
	}

	var attrs []slog.Attr
	r.Attrs(func(a slog.Attr) bool {
		attrs = append(attrs, a)
		return true
	})
	want := []struct{ key, value string }{
		{"version", b.version},
		{"commit", b.commit},
		{"dirty", b.dirty},
		{"go", b.goVersion},
	}
	if len(attrs) != len(want) {
		t.Fatalf("record has %d attributes %v, want exactly %d (ADR 0035 §4)", len(attrs), attrs, len(want))
	}
	for i, w := range want {
		a := attrs[i]
		if a.Key != w.key {
			t.Errorf("attribute %d key = %q, want %q (ADR 0035 §4)", i, a.Key, w.key)
		}
		if a.Value.Kind() != slog.KindString {
			t.Errorf("attribute %q kind = %v, want %v (ADR 0035 §4)", a.Key, a.Value.Kind(), slog.KindString)
			continue
		}
		if got := a.Value.String(); got != w.value {
			t.Errorf("attribute %q value = %q, want %q (ADR 0035 §4)", a.Key, got, w.value)
		}
	}
}

// TestLogBuildTextHandler pins ADR 0035 §4 and §6: over slog's text handler,
// for values whose bytes are all at or below 0x7E, the record is one line
// that ends with " msg=starting ", then the -version line without its
// leading "strata ", then a newline.
func TestLogBuildTextHandler(t *testing.T) {
	builds := []build{
		{version: "v0.1.0", commit: testRevision, dirty: "false", goVersion: "go1.27.1"},
		{version: "(devel)", commit: "unknown", dirty: "unknown", goVersion: testDevelGo},
	}
	for _, b := range builds {
		var buf bytes.Buffer
		logBuild(slog.New(slog.NewTextHandler(&buf, nil)), b)
		out := buf.String()
		if n := strings.Count(out, "\n"); n != 1 {
			t.Errorf("text handler output %q has %d lines, want exactly 1 (ADR 0035 §4)", out, n)
		}
		suffix := " msg=starting " + strings.TrimPrefix(b.String(), "strata ") + "\n"
		if !strings.HasSuffix(out, suffix) {
			t.Errorf("text handler output = %q, want it to end with %q (ADR 0035 §4, §6)", out, suffix)
		}
	}
}

// TestCurrentBuild pins ADR 0035 §1 and §6 in the test binary itself:
// goVersion is runtime.Version(), dirty is one of its three values, and no
// field is empty. A go test binary carries no VCS settings and its
// Main.Version is not pinned, so commit and version are not checked.
func TestCurrentBuild(t *testing.T) {
	b := currentBuild()
	if b.goVersion != runtime.Version() {
		t.Errorf("currentBuild().goVersion = %q, want runtime.Version() %q (ADR 0035 §1, §6)", b.goVersion, runtime.Version())
	}
	switch b.dirty {
	case "true", "false", "unknown":
	default:
		t.Errorf("currentBuild().dirty = %q, want true, false or unknown (ADR 0035 §1, §6)", b.dirty)
	}
	for _, f := range []struct{ name, value string }{
		{"version", b.version},
		{"commit", b.commit},
		{"dirty", b.dirty},
		{"goVersion", b.goVersion},
	} {
		if f.value == "" {
			t.Errorf("currentBuild(): field %s is empty; every field is non-empty (ADR 0035 §1, §6)", f.name)
		}
	}
	if s := b.String(); !strings.HasPrefix(s, "strata version=") {
		t.Errorf("currentBuild().String() = %q, want it to begin with %q (ADR 0035 §2)", s, "strata version=")
	}
}
