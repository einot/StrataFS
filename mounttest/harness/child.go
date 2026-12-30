package harness

import (
	"fmt"
	"io"
	"os"
	"regexp"
	"strings"
	"time"
)

// goneLimit is how long a process may take to be gone after a signal, or the
// worker after its last call (ADR 0075 §4).
const goneLimit = 10 * time.Second

// environment gives PATH, HOME and extra, and nothing else of the environment
// of the suite, so that no credential reaches a child.
func environment(extra ...string) []string {
	var env []string
	for _, name := range []string{"PATH", "HOME"} {
		if value, ok := os.LookupEnv(name); ok {
			env = append(env, name+"="+value)
		}
	}
	return append(env, extra...)
}

// tail gives the last lines of a log, without the name of the machine.
func tail(f *os.File, lines int) string {
	const most = 4 << 20
	info, err := f.Stat()
	if err != nil {
		return fmt.Sprintf("(the log cannot be read: %v)", err)
	}
	start := max(0, info.Size()-most)
	text, err := io.ReadAll(io.NewSectionReader(f, start, info.Size()-start))
	if err != nil {
		return fmt.Sprintf("(the log cannot be read: %v)", err)
	}
	all := strings.Split(strings.TrimRight(string(text), "\n"), "\n")
	if len(all) > lines {
		all = all[len(all)-lines:]
	}
	return withoutHost(strings.Join(all, "\n"))
}

// withoutHost replaces the name of the machine, which sudo prints in some of
// its errors, and which no report may contain.
func withoutHost(text string) string {
	host, err := os.Hostname()
	if err != nil || host == "" || host == "localhost" {
		return text
	}
	short, _, _ := strings.Cut(host, ".")
	for _, name := range []string{host, short} {
		if name == "" {
			continue
		}
		text = regexp.MustCompile(`\b`+regexp.QuoteMeta(name)+`\b`).ReplaceAllString(text, "MACHINE")
	}
	return text
}
