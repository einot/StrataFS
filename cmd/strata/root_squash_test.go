package main

// Clean-room test for what strata logs about root squash, issue #6, written
// without reading the implementation, from ADR 0043
// (docs/adr/0043-a-claim-to-be-root-is-squashed-unless-the-operator-allows-it.md)
// section 3 (logRootSquash and its table) and section 7 (S4). captureHandler
// and capturedLog are version_test.go's. ADR 0049 writes long flags with two
// dashes, so the two records that name the flag say --allow-root.
//
// That runMount passes --allow-root on is tested in mount_run_test.go: to
// logRootSquash by TestMt69RootWarnings, and to the server by TestMt69Access.
// Both judge the flags themselves and call runMount. That run, which judges the
// flags of a real command line, passes --allow-root on to runMount is tested there
// by TestMt69WholeRun, with the flag and without it.

import (
	"log/slog"
	"testing"
)

// TestLogRootSquash covers S4 (ADR 0043 section 3): the exact records, their
// levels, messages, attributes and order, with nothing put on the logger
// itself.
func TestLogRootSquash(t *testing.T) {
	type record struct {
		level  slog.Level
		msg    string
		nobody bool // whether the record carries nobody, 65534, its one attribute
	}
	on := record{slog.LevelInfo, "root squash is on: a client claiming uid or gid 0 acts as nobody", true}
	off := record{slog.LevelWarn, "root squash is off (--allow-root): anyone who can reach the port can act as root in " +
		"this filesystem", false}
	rootOwned := record{slog.LevelWarn, "the root directory belongs to uid 0, whom no client can act as: to give it " +
		"another owner, start strata once with --allow-root and chown it through the mount", false}

	for _, tc := range []struct {
		name      string
		allowRoot bool
		rootOwner uint32
		want      []record
	}{
		{"squash on, root directory of 501", false, 501, []record{on}},
		{"squash on, root directory of 0", false, 0, []record{on, rootOwned}},
		{"squash off, root directory of 501", true, 501, []record{off}},
		{"squash off, root directory of 0", true, 0, []record{off}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			captured := &capturedLog{}
			logRootSquash(slog.New(captureHandler{log: captured}), tc.allowRoot, tc.rootOwner)

			if len(captured.preAttrs) != 0 || len(captured.groups) != 0 {
				t.Errorf("logRootSquash attached attrs %v or groups %v to the logger, want none (ADR 0043 section 3)",
					captured.preAttrs, captured.groups)
			}
			if len(captured.records) != len(tc.want) {
				t.Fatalf("logRootSquash logged %d records, want %d (ADR 0043 section 3): %v", len(captured.records),
					len(tc.want), captured.records)
			}
			for i, want := range tc.want {
				r := captured.records[i]
				if r.Level != want.level || r.Message != want.msg {
					t.Errorf("record %d = %v %q, want %v %q (ADR 0043 section 3)", i, r.Level, r.Message, want.level,
						want.msg)
				}
				var attrs []slog.Attr
				r.Attrs(func(a slog.Attr) bool {
					attrs = append(attrs, a)
					return true
				})
				if !want.nobody {
					if len(attrs) != 0 {
						t.Errorf("record %d has the attributes %v, want none (ADR 0043 section 3)", i, attrs)
					}
					continue
				}
				if len(attrs) != 1 || attrs[0].Key != "nobody" {
					t.Errorf("record %d has the attributes %v, want nobody alone (ADR 0043 section 3)", i, attrs)
					continue
				}
				if v := attrs[0].Value; v.Kind() != slog.KindUint64 || v.Uint64() != 65534 {
					t.Errorf("record %d: nobody = %v, of kind %v, want 65534, of kind %v (ADR 0043 section 3)", i, v,
						v.Kind(), slog.KindUint64)
				}
			}
		})
	}
}
