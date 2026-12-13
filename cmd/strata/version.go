package main

// The build that produced this binary, as --version prints it and the first
// log record names it.
//
// Spec: docs/adr/0035-the-binary-names-the-build-that-made-it.md §1, §2, §4

import (
	"log/slog"
	"runtime"
	"runtime/debug"
	"strconv"
)

// unknown stands in for any value Go did not record, so that no field is ever
// empty and the line keeps one shape (ADR 0035 Assumption 3).
const unknown = "unknown"

// build is what strata reports about the build that produced it.
type build struct {
	version   string
	commit    string
	dirty     string
	goVersion string
}

// readBuild turns Go's build information into a build. info may be nil.
//
// Values are taken verbatim: (devel) and a +dirty suffix are what go version
// -m shows for the same binary. dirty comes only from vcs.modified, since
// without it nothing says whether the tree was clean (ADR 0035 §1).
func readBuild(info *debug.BuildInfo, goVersion string) build {
	b := build{version: unknown, commit: unknown, dirty: unknown, goVersion: unknown}
	if goVersion != "" {
		b.goVersion = goVersion
	}
	if info == nil {
		return b
	}
	if info.GoVersion != "" {
		b.goVersion = info.GoVersion
	}
	if info.Main.Version != "" {
		b.version = info.Main.Version
	}
	for _, s := range info.Settings {
		switch s.Key {
		case "vcs.revision":
			if s.Value != "" {
				b.commit = s.Value
			}
		case "vcs.modified":
			if s.Value == "true" || s.Value == "false" {
				b.dirty = s.Value
			}
		}
	}
	return b
}

// currentBuild is readBuild of this binary's own build information and
// runtime.Version().
func currentBuild() build {
	info, _ := debug.ReadBuildInfo()
	return readBuild(info, runtime.Version())
}

// String returns the line strata --version prints, without a newline.
func (b build) String() string {
	return "strata version=" + encodeValue(b.version) +
		" commit=" + encodeValue(b.commit) +
		" dirty=" + encodeValue(b.dirty) +
		" go=" + encodeValue(b.goVersion)
}

// encodeValue writes s as it is when every byte is printable ASCII other than
// '"' and '=', and quoted otherwise. Up to 0x7E this is when slog's text
// handler quotes, so a pair reads the same in the --version line and in the
// startup record (ADR 0035 §2).
func encodeValue(s string) string {
	if s == "" {
		return strconv.Quote(s)
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c < 0x21 || c > 0x7E || c == '"' || c == '=' {
			return strconv.Quote(s)
		}
	}
	return s
}

// logBuild logs the record that names this build, at Info. The attributes go
// on the record rather than the logger, so that nothing logged later carries
// them (ADR 0035 §4).
func logBuild(log *slog.Logger, b build) {
	log.Info("starting", "version", b.version, "commit", b.commit, "dirty", b.dirty, "go", b.goVersion)
}
