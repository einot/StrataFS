//go:build unix

package main

// A clean-room test of "strata admin create" with a --bucket that is a symbolic link to the
// directory of the bucket, written without reading the implementation, from
// docs/adr/0067-a-filesystem-has-a-level-that-only-rises-and-strata-create-writes-fsinfo-last.md
// section 6 and docs/adr/0036-bucket-names-a-whole-bucket-and-read-only-creates-nothing.md
// section 3. The helpers are in create_helpers_test.go.

import "testing"

const cr67LinkRef = "ADR 0067 section 6; ADR 0036 section 3, a symbolic link to an existing directory"

// TestCr67CreateThroughALink: the filesystem is made in the directory that the link leads
// to, and a directory that is in use is refused through a link too, and not changed.
func TestCr67CreateThroughALink(t *testing.T) {
	t.Run("an empty directory", func(t *testing.T) {
		base := t.TempDir()
		dir := cr67Mkdir(t, base+"/bucket")
		link := cr67Link(t, dir, base+"/alias")
		c := cr67Defaults(dir, "")
		c.bucket = link
		got := cr67Run(t, t.Context(), processCreateEnv(), cr67Args(link, "")...)
		cr67WantCreated(t, "strata admin create through a link to an empty directory", cr67LinkRef, got, c)
	})
	t.Run("a directory with a foreign file", func(t *testing.T) {
		base := t.TempDir()
		dir := cr67Mkdir(t, base+"/bucket")
		link := cr67Link(t, dir, base+"/alias")
		cr67WriteFile(t, dir+"/notes.txt", []byte("x"), 0o644)
		// The tree of base has the directory, and the link itself.
		before := cr67Tree(t, base)
		const what = "strata admin create through a link to a directory with a foreign file"
		got := cr67Run(t, t.Context(), processCreateEnv(), cr67Args(link, "")...)
		cr67WantStopLike(t, what, cr67LinkRef, got, "local:",
			` holds no strata filesystem, but it holds "notes.txt", which strata did not write`)
		cr67WantSame(t, what, cr67LinkRef, base, before)
	})
}
