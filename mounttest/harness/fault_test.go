package harness_test

// A build of strata with a fault. It needs git and go, and neither Linux nor a
// mount.
//
// Spec: ADR 0075 §9 (a fault is a patch, the checkout is never changed, a patch
// that does not fit fails, and so does a copy that does not build)

import (
	"context"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"stratafs.test/mounttest/harness"
)

// needGitAndGo fails if a tool is missing. It takes away every variable that the
// user or a caller has set for git, for the git of this test and for that of
// BuildFault. Some of them would let git write outside the directory of a test.
func needGitAndGo(t *testing.T) {
	t.Helper()
	for _, tool := range []string{"git", "go"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Fatalf("setup: this test needs %s in PATH: %v", tool, err)
		}
	}
	for _, v := range os.Environ() {
		name, _, _ := strings.Cut(v, "=")
		if !strings.HasPrefix(name, "GIT_") {
			continue
		}
		// Setenv first, since it restores the old value after the test.
		t.Setenv(name, "")
		must(t, os.Unsetenv(name))
	}
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
}

// gitFile is a file below .git of the source. No copy may have it.
const gitFile = "of-the-source"

// makeSource makes a small module whose cmd/strata prints "good". It has two
// checkouts of their own below it: a is a worktree, where .git is a file, and b
// is a repository, where .git is a directory.
func makeSource(t *testing.T) string {
	t.Helper()
	dir := realDir(t)
	files := map[string]string{
		"go.mod":                         "module strata\n\ngo 1.24\n",
		"cmd/strata/main.go":             "package main\n\nimport \"fmt\"\n\nfunc main() {\n\tfmt.Println(\"good\")\n}\n",
		".git/" + gitFile:                "made up\n",
		".claude/other/notes.txt":        "notes\n",
		".claude/worktrees/a/.git":       "gitdir: /no/such/directory\n",
		".claude/worktrees/a/beside.txt": "a\n",
		".claude/worktrees/b/.git/HEAD":  "ref: refs/heads/main\n",
		".claude/worktrees/b/beside.txt": "b\n",
	}
	for name, text := range files {
		path := filepath.Join(dir, name)
		must(t, os.MkdirAll(filepath.Dir(path), 0o755))
		must(t, os.WriteFile(path, []byte(text), 0o644))
	}
	return dir
}

// writePatch writes a patch for makeSource that replaces the line old of main
// by the line new.
func writePatch(t *testing.T, old, new string) string {
	t.Helper()
	lines := []string{
		"diff --git a/cmd/strata/main.go b/cmd/strata/main.go",
		"--- a/cmd/strata/main.go",
		"+++ b/cmd/strata/main.go",
		"@@ -3,5 +3,5 @@",
		" import \"fmt\"",
		" ",
		" func main() {",
		"-\t" + old,
		"+\t" + new,
		" }",
	}
	path := filepath.Join(realDir(t), "fault.patch")
	must(t, os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o644))
	return path
}

// treeOf gives the mode of everything below dir, and the bytes of each file.
func treeOf(t *testing.T, dir string) map[string]string {
	t.Helper()
	tree := map[string]string{}
	must(t, filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		name, err := filepath.Rel(dir, path)
		if err != nil {
			return err
		}
		tree[name] = info.Mode().String()
		if info.Mode().IsRegular() {
			b, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			tree[name] += " " + string(b)
		}
		return nil
	}))
	return tree
}

// output runs a command, which has a minute, and gives what it prints.
func output(t *testing.T, name string, args ...string) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	out, err := exec.CommandContext(ctx, name, args...).CombinedOutput()
	if err != nil {
		t.Fatalf("%s %q: %v\n%s", name, args, err, out)
	}
	return string(out)
}

func TestBuildFault(t *testing.T) {
	needGitAndGo(t)
	const good = `fmt.Println("good")`
	cases := []struct {
		name     string
		old, new string
		isBuilt  bool
	}{
		{"a patch that fits", good, `fmt.Println("bad")`, true},
		{"a patch that does not fit", `fmt.Println("other")`, `fmt.Println("bad")`, false},
		{"a tree that does not build", good, `fmt.Println("bad"`, false},
	}
	for _, c := range cases {
		// In a repository, git apply takes the paths of a patch from its top. It
		// passes over those outside the current directory, and gives no error.
		for _, isInRepo := range []bool{false, true} {
			name := c.name
			if isInRepo {
				name += " below a repository"
			}
			t.Run(name, func(t *testing.T) {
				source := makeSource(t)
				patch := writePatch(t, c.old, c.new)
				outer := realDir(t)
				if isInRepo {
					output(t, "git", "init", "-q", outer)
				}
				dir := filepath.Join(outer, "runs")
				must(t, os.Mkdir(dir, 0o755))

				before := treeOf(t, source)
				var binary string
				err := within(t, 5*time.Minute, "BuildFault", func() error {
					var err error
					binary, err = harness.BuildFault(source, patch, dir)
					return err
				})
				if after := treeOf(t, source); !reflect.DeepEqual(after, before) {
					t.Errorf("the source was changed: got %q, want %q", after, before)
				}
				if !c.isBuilt {
					failureOf(t, err, harness.ClassHarness)
					return
				}
				must(t, err)
				if !filepath.IsAbs(binary) {
					t.Errorf("the path of the binary is %q, want an absolute one", binary)
				}
				if got := output(t, binary); got != "bad\n" {
					t.Errorf("the binary prints %q, want %q", got, "bad\n")
				}

				// The plain directory beside the two checkouts is copied. So it also shows
				// that the copy is still there to be looked at.
				hasOther := false
				for path := range treeOf(t, dir) {
					switch {
					case strings.HasSuffix(path, "/.claude/other/notes.txt"):
						hasOther = true
					case filepath.Base(path) == gitFile,
						strings.Contains(path+"/", "/.claude/worktrees/a/"),
						strings.Contains(path+"/", "/.claude/worktrees/b/"):
						t.Errorf("the copy has %s", path)
					}
				}
				if !hasOther {
					t.Errorf("no copy of .claude/other/notes.txt is below %s", dir)
				}
			})
		}
	}
}
