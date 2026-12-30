package harness_test

// The parts of the harness that need neither Linux nor a mount.
//
// Spec: ADR 0075 §2 (the variables), §3 (the mount command, what is mounted
// below a directory), §7 (the written bytes, the file of a history), §8 (a crash
// is a step of a history)

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"stratafs.test/mounttest/harness"
)

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// failureOf gives the failure in err, which must be of the given class.
func failureOf(t *testing.T, err error, class harness.Class) *harness.Failure {
	t.Helper()
	var f *harness.Failure
	if !errors.As(err, &f) || f == nil {
		t.Fatalf("got %v, want a failure of the class %s", err, class)
	}
	if f.Class != class {
		t.Fatalf("got a failure of the class %s, want %s: %s", f.Class, class, f.Text)
	}
	return f
}

// within gives the error of do. It ends the test if do takes longer than limit.
func within(t *testing.T, limit time.Duration, what string, do func() error) error {
	t.Helper()
	done := make(chan error, 1)
	go func() { done <- do() }()
	select {
	case err := <-done:
		return err
	case <-time.After(limit):
		t.Fatalf("%s has not ended after %s", what, limit)
		return nil
	}
}

// fillByte is the formula of Fill for one place, written a second time.
func fillByte(fill uint64, o int64) byte {
	x := fill + (uint64(o/8)+1)*0x9E3779B97F4A7C15
	x ^= x >> 30
	x *= 0xBF58476D1CE4E5B9
	x ^= x >> 27
	x *= 0x94D049BB133111EB
	x ^= x >> 31
	if b := byte(x >> (8 * (o % 8))); b != 0 {
		return b
	}
	return 1
}

func TestFill(t *testing.T) {
	const size = 20000
	numbers := []uint64{0, 1, 2, 400, 1 << 40, 1<<64 - 1}
	var all [][]byte
	for _, fill := range numbers {
		whole := make([]byte, size)
		harness.Fill(fill, 0, whole)
		for i, b := range whole {
			if want := fillByte(fill, int64(i)); b != want {
				t.Fatalf("Fill(%d) at %d gives 0x%02x, want 0x%02x", fill, i, b, want)
			}
			if b == 0 {
				t.Fatalf("Fill(%d) at %d gives 0", fill, i)
			}
		}
		for _, r := range [][2]int{{0, 1}, {1, 2}, {3, 16}, {7, 9}, {8, 16}, {107, 4097}, {4095, 4096}, {4096, 12288}, {13, 13}, {19999, 20000}} {
			part := make([]byte, r[1]-r[0])
			harness.Fill(fill, int64(r[0]), part)
			if !bytes.Equal(part, whole[r[0]:r[1]]) {
				t.Errorf("Fill(%d) of the places %d to %d differs from the whole range", fill, r[0], r[1])
			}
		}
		all = append(all, whole)
	}
	for i := range all {
		for j := range i {
			if bytes.Equal(all[i][:64], all[j][:64]) {
				t.Errorf("Fill(%d) and Fill(%d) give the same bytes", numbers[i], numbers[j])
			}
		}
	}
}

func lineOf(t *testing.T, s harness.Step) string {
	t.Helper()
	b, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	return string(b) + "\n"
}

// The names of the fields stay, since fixed tests keep old histories.
func TestTheFieldsOfACrash(t *testing.T) {
	fieldsOf := func(op harness.Op) map[string]any {
		t.Helper()
		b, err := json.Marshal(op)
		must(t, err)
		var fields map[string]any
		must(t, json.Unmarshal(b, &fields))
		return fields
	}
	crash := fieldsOf(harness.Op{Kind: harness.OpCrash, Signal: "KILL", Lost: true, During: true, Delay: 1500})
	plain := fieldsOf(harness.Op{Kind: harness.OpMkdir, Path: "d", Mode: 0o755})
	for name, want := range map[string]any{"signal": "KILL", "lost": true, "during": true, "delay": 1500.0} {
		if got := crash[name]; got != want {
			t.Errorf("a crash has %q: %v, want %v", name, got, want)
		}
		if got, isThere := plain[name]; isThere {
			t.Errorf("a mkdir has %q: %v, want no such field", name, got)
		}
	}
}

func TestReadHistory(t *testing.T) {
	ops := []harness.Op{
		{Kind: harness.OpMkdir, Path: "a b/ö", Mode: 0o755},
		{Kind: harness.OpCreate, Path: "f", Slot: 7, Mode: 0o644},
		{Kind: harness.OpWrite, Slot: 7, Off: 4095, Len: 65537, Fill: 1<<64 - 1},
		{Kind: harness.OpRestart},
		{Kind: harness.OpRename, Path: "f", To: "g"},
		{Kind: harness.OpCrash, Signal: "KILL", Lost: true, During: true, Delay: 1<<53 + 1},
	}
	var sent, done []string
	for i, op := range ops {
		s := harness.Step{N: i, Op: op, Sent: 5}
		sent = append(sent, lineOf(t, s))
		s.Result = &harness.Result{Errno: "ENOENT", Took: 3}
		s.Done = 9
		done = append(done, lineOf(t, s))
	}
	var both []string
	for i := range ops {
		both = append(both, sent[i], done[i])
	}
	join := func(lines ...string) string { return strings.Join(lines, "") }

	good := []struct {
		name string
		file string
		want []harness.Op
	}{
		{"without results", join(sent...), ops},
		{"with results only", join(done...), ops},
		{"each line twice, without and with its result", join(both...), ops},
		{"not in order", join(sent[2], sent[0], done[2], sent[1], done[0]), ops[:3]},
		{"the last line is cut off", join(sent[0], sent[1], sent[2][:len(sent[2])/2]), ops[:2]},
		{"the result of the last step is cut off", join(sent[0], sent[1], done[1][:len(done[1])-9]), ops[:2]},
		{"an empty file", "", nil},
	}
	for _, c := range good {
		t.Run(c.name, func(t *testing.T) {
			got, err := harness.ReadHistory(strings.NewReader(c.file))
			if err != nil {
				t.Fatal(err)
			}
			if len(got) != len(c.want) || (len(got) > 0 && !reflect.DeepEqual(got, c.want)) {
				t.Errorf("got %+v, want %+v", got, c.want)
			}
			// It compares with ==, which the suite needs for steps.
			if !slices.Equal(got, c.want) {
				t.Errorf("by ==: got %+v, want %+v", got, c.want)
			}
		})
	}

	bad := []struct {
		name string
		file string
	}{
		{"a line in the middle is no JSON", join(sent[0], "this is no step\n", sent[1])},
		{"a line in the middle is cut off", join(sent[0], sent[1][:len(sent[1])/2]+"\n", sent[2])},
		{"a line in the middle is no step", join(sent[0], "{\"other\":1}\n", sent[1])},
	}
	for _, c := range bad {
		t.Run(c.name, func(t *testing.T) {
			if got, err := harness.ReadHistory(strings.NewReader(c.file)); err == nil {
				t.Errorf("got no error, but %+v", got)
			}
		})
	}
}

func TestParseMountLine(t *testing.T) {
	const options = "vers=3,tcp,port=20517,mountport=20517,noresvport,nosuid,nodev,nolocks,locallocks"
	const line = "  sudo mount -t nfs -o " + options + " 127.0.0.1:/ /tmp/strata-mnt\n"
	const around = "strata: serving\n\nMount it with:\n"

	for name, output := range map[string]string{"alone": line, "between other lines": around + line + "\nMore text\n"} {
		got, port, err := harness.ParseMountLine(output)
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if got != options || port != 20517 {
			t.Errorf("%s: got the options %q and the port %d, want %q and 20517", name, got, port, options)
		}
	}

	bad := map[string]string{
		"nothing":               "",
		"no line":               around,
		"two lines":             around + line + line,
		"another host":          strings.Replace(line, "127.0.0.1", "127.0.0.2", 1),
		"another mount point":   strings.Replace(line, "/tmp/strata-mnt", "/mnt/strata", 1),
		"a longer mount point":  strings.Replace(line, "/tmp/strata-mnt", "/tmp/strata-mnt2", 1),
		"no port":               strings.ReplaceAll(line, "port=20517,", ""),
		"only the port of MNT":  strings.Replace(line, ",port=20517", "", 1),
		"a port that is no one": strings.Replace(line, ",port=20517", ",port=x", 1),
		"another type":          strings.Replace(line, "-t nfs ", "-t nfs4 ", 1),
	}
	for name, output := range bad {
		if got, port, err := harness.ParseMountLine(output); err == nil {
			t.Errorf("%s: got no error, but the options %q and the port %d", name, got, port)
		}
	}
}

func TestMountsBelow(t *testing.T) {
	const dir = "/tmp/mounttest-0123456789abcdef"
	line := func(id, point, rest string) string {
		return id + " 24 0:50 / " + point + " rw,relatime shared:1 - " + rest + "\n"
	}
	const nfs = "nfs 127.0.0.1:/ rw,vers=3,port=20517"
	others := line("24", "/", "ext4 /dev/root rw") + line("25", "/tmp", "tmpfs tmpfs rw") + line("26", "/proc", "proc proc rw")

	cases := []struct {
		name string
		info string
		want []string
	}{
		{"nothing", others, nil},
		{"the directory itself", others + line("90", dir, nfs), []string{dir}},
		{"below it", others + line("90", dir+"/mnt", nfs), []string{dir + "/mnt"}},
		{"a neighbour whose name begins the same", others + line("90", dir+"0/mnt", nfs) + line("91", dir+"-x", nfs), nil},
		{"two levels", line("90", dir+"/mnt", nfs) + others + line("91", dir+"/mnt/a/b", nfs), []string{dir + "/mnt/a/b", dir + "/mnt"}},
		{"three levels, in another order", line("91", dir+"/mnt/a", nfs) + line("90", dir, nfs) + line("92", dir+"/mnt", nfs), []string{dir + "/mnt/a", dir + "/mnt", dir}},
		{"the directory only as a source", others + "90 24 0:50 " + dir + " /mnt rw - ext4 " + dir + " rw\n", nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := harness.MountsBelow(c.info, dir); !slices.Equal(got, c.want) {
				t.Errorf("got %q, want %q", got, c.want)
			}
		})
	}
}

// setOnly sets the given variables of the harness, and unsets the others.
func setOnly(t *testing.T, vars map[string]string) {
	t.Helper()
	for _, name := range []string{harness.EnvMachine, harness.EnvBinary, harness.EnvKind, harness.EnvDir, harness.EnvSeed, harness.EnvReplay} {
		// Setenv first, since it restores the old value after the test.
		t.Setenv(name, vars[name])
		if _, isSet := vars[name]; !isSet {
			if err := os.Unsetenv(name); err != nil {
				t.Fatal(err)
			}
		}
	}
}

func TestFromEnvWithoutAMachine(t *testing.T) {
	setOnly(t, nil)
	if _, told, err := harness.FromEnv(); told || err != nil {
		t.Errorf("nothing is set: told is %v and the error is %v, want false and none", told, err)
	}
	// Without the machine, the others are not looked at.
	setOnly(t, map[string]string{harness.EnvBinary: "strata", harness.EnvSeed: "x", harness.EnvDir: "/no such directory"})
	if _, told, err := harness.FromEnv(); told || err != nil {
		t.Errorf("only others are set: told is %v and the error is %v, want false and none", told, err)
	}
}

// goodVars gives settings that FromEnv accepts on Linux, with dir as EnvDir.
func goodVars(t *testing.T, dir string) map[string]string {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if exe, err = filepath.EvalSymlinks(exe); err != nil {
		t.Fatal(err)
	}
	return map[string]string{
		harness.EnvMachine: "throwaway",
		harness.EnvBinary:  exe,
		harness.EnvKind:    "made-up",
		harness.EnvDir:     dir,
	}
}

func TestFromEnvRefusesAnotherMachine(t *testing.T) {
	for _, machine := range []string{"mine", "Throwaway", "throwaway ", "1"} {
		vars := goodVars(t, t.TempDir())
		vars[harness.EnvMachine] = machine
		setOnly(t, vars)
		if _, _, err := harness.FromEnv(); err == nil {
			t.Errorf("%s=%q gave no error", harness.EnvMachine, machine)
		}
	}
}

// needAUserOnLinux skips where FromEnv refuses every settings (ADR 0075 §2).
func needAUserOnLinux(t *testing.T) {
	t.Helper()
	if runtime.GOOS != "linux" {
		t.Skip("the harness refuses any system but Linux")
	}
	if os.Getuid() == 0 {
		t.Skip("the harness refuses the user id 0")
	}
}

// realDir makes a directory and gives its path without symbolic links.
func realDir(t *testing.T) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestFromEnvRefuses(t *testing.T) {
	needAUserOnLinux(t)
	dir := realDir(t)
	if err := os.Mkdir(filepath.Join(dir, "a b"), 0o755); err != nil {
		t.Fatal(err)
	}
	// Without a change they are good, so each error below is from its change.
	setOnly(t, goodVars(t, dir))
	if _, told, err := harness.FromEnv(); !told || err != nil {
		t.Fatalf("good settings: told is %v and the error is %v", told, err)
	}

	cases := []struct {
		name  string
		vars  map[string]string
		unset string
	}{
		{"a binary that is not absolute", map[string]string{harness.EnvBinary: "bin/strata"}, ""},
		{"no binary", nil, harness.EnvBinary},
		{"no kind", nil, harness.EnvKind},
		{"a history that is not absolute", map[string]string{harness.EnvReplay: "history.jsonl"}, ""},
		{"a directory with a space", map[string]string{harness.EnvDir: filepath.Join(dir, "a b")}, ""},
		{"a directory that does not exist", map[string]string{harness.EnvDir: filepath.Join(dir, "gone")}, ""},
		{"a seed that is a word", map[string]string{harness.EnvSeed: "seven"}, ""},
		{"a seed below 0", map[string]string{harness.EnvSeed: "-1"}, ""},
		{"a seed that is not decimal", map[string]string{harness.EnvSeed: "0x10"}, ""},
		{"a seed that is too large", map[string]string{harness.EnvSeed: "18446744073709551616"}, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			vars := goodVars(t, dir)
			for name, value := range c.vars {
				vars[name] = value
			}
			delete(vars, c.unset)
			setOnly(t, vars)
			if s, _, err := harness.FromEnv(); err == nil {
				t.Errorf("got no error, but %+v", s)
			}
		})
	}
}

func TestFromEnvResolves(t *testing.T) {
	needAUserOnLinux(t)
	base := realDir(t)
	dir := filepath.Join(base, "real")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(dir, filepath.Join(base, "link")); err != nil {
		t.Fatal(err)
	}
	t.Chdir(base)
	for _, spelling := range []string{dir, dir + "/", filepath.Join(base, "link"), "real", "link", "./real/../real"} {
		setOnly(t, goodVars(t, spelling))
		s, told, err := harness.FromEnv()
		if !told || err != nil {
			t.Errorf("%q: told is %v and the error is %v", spelling, told, err)
			continue
		}
		if s.Dir != dir {
			t.Errorf("%q gives the directory %q, want %q", spelling, s.Dir, dir)
		}
		if s.HasSeed || s.Replay != "" || s.Kind != "made-up" {
			t.Errorf("%q gives %+v, want no seed, no history and the kind made-up", spelling, s)
		}
	}

	replay := filepath.Join(base, "history.jsonl")
	if err := os.WriteFile(replay, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	vars := goodVars(t, dir)
	vars[harness.EnvSeed] = "18446744073709551615"
	vars[harness.EnvReplay] = replay
	setOnly(t, vars)
	s, told, err := harness.FromEnv()
	if !told || err != nil {
		t.Fatalf("told is %v and the error is %v", told, err)
	}
	if !s.HasSeed || s.Seed != 1<<64-1 || s.Replay != replay || s.Binary != vars[harness.EnvBinary] {
		t.Errorf("got %+v", s)
	}

	// Without a directory, it is the one for temporary files.
	delete(vars, harness.EnvDir)
	setOnly(t, vars)
	want, err := filepath.EvalSymlinks(os.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if s, _, err := harness.FromEnv(); err != nil || s.Dir != want {
		t.Errorf("without a directory: got %q and %v, want %q", s.Dir, err, want)
	}
}
