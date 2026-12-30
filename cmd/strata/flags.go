package main

// The command line's flag convention: a long flag takes two dashes, and a
// one-letter flag takes one. The flag package accepts either for both, so
// strata keeps its FlagSet for the definitions and reads the arguments itself.
//
// Spec: docs/adr/0049-a-long-flag-takes-two-dashes-and-a-one-letter-flag-takes-one.md §1 to §6;
// docs/adr/0070-strata-only-mounts-and-strata-admin-describes-and-checks-a-filesystem.md §1;
// docs/adr/0069-the-new-backend-answers-each-call-from-one-view-and-a-read-waits-while-the-store-is-away.md §17

import (
	"flag"
	"fmt"
	"io"
	"strings"
	"unicode/utf8"
)

// flagLetters gives each one-letter flag its long name.
var flagLetters = map[byte]string{
	'b': "bucket",
	'e': "endpoint",
	'h': "help",
	'l': "listen",
	'r': "read-only",
	'v': "verbose",
	'V': "version",
}

// usageError says that the command line is wrong.
type usageError struct {
	err  error
	hint string // the line after the error; empty for the one that names --help of the FlagSet
}

func (e usageError) Error() string { return e.err.Error() }

func (e usageError) Unwrap() error { return e.err }

// usageErrorf is fmt.Errorf as a usageError.
func usageErrorf(format string, args ...any) error {
	return usageError{err: fmt.Errorf(format, args...)}
}

// commandErrorf is usageErrorf for a fault after which the operator needs the list
// of commands, and not that of the flags.
func commandErrorf(format string, args ...any) error {
	return usageError{err: fmt.Errorf(format, args...), hint: `Run "strata admin --help" to list the commands.`}
}

// parseFlags reads args into fs. It returns nil, flag.ErrHelp when help was asked
// for, or a usageError. It prints nothing.
//
// The arguments are read from left to right and the first fault is the one
// reported.
func parseFlags(fs *flag.FlagSet, args []string) error {
	for len(args) > 0 {
		arg := args[0]
		args = args[1:]

		var err error
		switch {
		case arg == "--":
			if len(args) == 0 {
				return nil
			}
			return strayArgument(fs, args[0])
		case len(arg) < 2 || arg[0] != '-':
			return strayArgument(fs, arg)
		case arg[1] == '-':
			args, err = parseLong(fs, arg, args)
		default:
			args, err = parseLetters(fs, arg, args)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// strayArgument refuses arg, which is not a flag. On the mount's command line a
// command's name, also an old one, gets a text of its own, since the operator most
// likely put the flags first.
func strayArgument(fs *flag.FlagSet, arg string) error {
	if fs.Name() == mountName {
		example := ""
		switch arg {
		case "create":
			example = "create"
		case "info", adminWord:
			example = "info"
		case "check", "verify":
			example = "check"
		case "test-store":
			example = "test-store"
		case "snapshots":
			return commandErrorf("unexpected argument %q: "+snapshotsGone, arg)
		}
		if example != "" {
			return commandErrorf("unexpected argument %q: a command comes first, as in \"%s --bucket BUCKET\"", arg, commandName(example))
		}
	}
	return usageErrorf("unexpected argument %q: %s takes only flags", arg, fs.Name())
}

// parseLong reads arg, which begins with two dashes, and returns what is left
// of rest, the arguments after it.
func parseLong(fs *flag.FlagSet, arg string, rest []string) ([]string, error) {
	name, value, hasValue := strings.Cut(arg[2:], "=")
	if name == "check" && fs.Name() == mountName {
		return nil, commandErrorf(`--check is now "strata admin test-store"`)
	}
	f := fs.Lookup(name)
	if f == nil {
		if err := refuseOldFlag(fs, name); err != nil {
			return nil, err
		}
		if len(name) == 1 && letterFlag(fs, rune(name[0])) != nil {
			return nil, usageErrorf("unknown flag --%s; did you mean -%s?", name, name)
		}
		return nil, usageErrorf("unknown flag %q", "--"+name)
	}

	given := "--" + name
	if !hasValue {
		if isBoolFlag(f) {
			value = "true"
		} else {
			var err error
			if value, rest, err = nextValue(f, given, rest); err != nil {
				return nil, err
			}
		}
	}
	return rest, setFlag(fs, f, given, value)
}

// refuseOldFlag refuses name if the mount or strata admin check had a flag of that name
// that moved or went, and returns nil for any other. The caller has found that fs does not
// define name. Its value is not looked at, so that a forgotten one does not hide what became
// of the flag.
//
// Spec: docs/adr/0069-the-new-backend-answers-each-call-from-one-view-and-a-read-waits-while-the-store-is-away.md §17;
// docs/adr/0070-strata-only-mounts-and-strata-admin-describes-and-checks-a-filesystem.md §1
func refuseOldFlag(fs *flag.FlagSet, name string) error {
	if fs.Name() == commandName("check") && name == "all" {
		return usageErrorf("--all is gone: strata admin check looks at the active state alone")
	}
	if fs.Name() != mountName {
		return nil
	}
	switch name {
	case "chunk-size", "uid", "gid":
		return commandErrorf(`--%s is now a flag of "strata admin create"`, name)
	case "snapshot-retention":
		return usageErrorf("--snapshot-retention is gone: strata keeps the last 16 states, and no flag changes that")
	case "verify-chunks":
		return usageErrorf("--verify-chunks is gone: strata checks every block that it fetches")
	}
	return nil
}

// parseLetters reads arg, which begins with one dash and is longer than that,
// and returns what is left of rest, the arguments after it.
func parseLetters(fs *flag.FlagSet, arg string, rest []string) ([]string, error) {
	letters := arg[1:]

	// Before any letter is read, so that a long flag given with one dash is
	// named as such, whatever letters it begins with.
	name, _, _ := strings.Cut(letters, "=")
	if fs.Lookup(name) != nil {
		return nil, usageErrorf("unknown flag -%s; did you mean --%s?", name, name)
	}
	if err := refuseOldFlag(fs, name); err != nil {
		return nil, err
	}

	for i, c := range letters {
		f := letterFlag(fs, c)
		if f == nil {
			if utf8.RuneCountInString(letters) == 1 {
				return nil, usageErrorf("unknown flag %q", arg)
			}
			return nil, usageErrorf("unknown flag %q: a long flag takes two dashes", arg)
		}

		given := "-" + string(c)
		value := "true"
		if !isBoolFlag(f) {
			// A known letter is one byte long.
			if i != len(letters)-1 {
				return nil, usageErrorf("unknown flag %q: %s takes its value as the next argument, and a long flag takes two dashes", arg, given)
			}
			var err error
			if value, rest, err = nextValue(f, given, rest); err != nil {
				return nil, err
			}
		}
		if err := setFlag(fs, f, given, value); err != nil {
			return nil, err
		}
	}
	return rest, nil
}

// letterFlag returns the flag of fs that the letter c stands for, or nil.
func letterFlag(fs *flag.FlagSet, c rune) *flag.Flag {
	// Checked before the conversion, which would turn a rune outside ASCII
	// into some other letter.
	if c >= utf8.RuneSelf {
		return nil
	}
	name, ok := flagLetters[byte(c)]
	if !ok {
		return nil
	}
	return fs.Lookup(name)
}

// isBoolFlag says whether f is a boolean, as the flag package decides it.
func isBoolFlag(f *flag.Flag) bool {
	b, ok := f.Value.(interface{ IsBoolFlag() bool })
	return ok && b.IsBoolFlag()
}

// nextValue takes f's value from the front of rest. given is the flag as the
// command line spells it.
//
// An argument that looks like a flag is refused, so that a forgotten value
// does not swallow the flag after it. A negative number does not look like one.
func nextValue(f *flag.Flag, given string, rest []string) (string, []string, error) {
	if len(rest) == 0 {
		return "", nil, usageErrorf("%s needs a value", given)
	}
	value := rest[0]
	if len(value) > 1 && value[0] == '-' && (value[1] < '0' || value[1] > '9') {
		return "", nil, usageErrorf("%s needs a value, but the next argument is %q: write --%s=VALUE for a value that begins with -", given, value, f.Name)
	}
	return value, rest[1:], nil
}

// setFlag sets f, and returns flag.ErrHelp if that asked for help. given is
// the flag as the command line spells it.
func setFlag(fs *flag.FlagSet, f *flag.Flag, given, value string) error {
	if value == "" {
		return usageErrorf("%s has an empty value", given)
	}
	if err := fs.Set(f.Name, value); err != nil {
		return usageErrorf("invalid value %q for %s: %w", value, given, err)
	}
	if f.Name == "help" && f.Value.String() == "true" {
		return flag.ErrHelp
	}
	return nil
}

// writeFlags writes the two lines of each flag of fs.
func writeFlags(w io.Writer, fs *flag.FlagSet) error {
	letters := make(map[string]string, len(flagLetters))
	for c, name := range flagLetters {
		letters[name] = "-" + string(rune(c)) + ","
	}

	var b strings.Builder
	fs.VisitAll(func(f *flag.Flag) {
		name, usage := flag.UnquoteUsage(f)
		fmt.Fprintf(&b, "  %3s --%s", letters[f.Name], f.Name)
		if name != "" {
			b.WriteString(" " + name)
		}
		b.WriteString("\n        " + usage)
		if f.DefValue != "" && f.DefValue != "false" {
			b.WriteString(" (default " + f.DefValue + ")")
		}
		b.WriteString("\n")
	})
	_, err := io.WriteString(w, b.String())
	return err
}
