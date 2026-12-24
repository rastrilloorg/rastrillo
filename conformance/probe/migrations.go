package main

import (
	"cmp"
	"fmt"
	"path"
	"testing/fstest"

	"amadan.net/rastrillo/rastrillo/migrate"
	"amadan.net/rastrillo/rastrillo/sessions"
	"amadan.net/rastrillo/spec/shared"
)

// releases lists the notes migrations of each release, as
// shared/README.md in rastrillo/spec has them.
var releases = map[string][]string{
	"1":        {"1/0001_init.sql"},
	"2":        {"1/0001_init.sql", "2/0002_pinned.sql"},
	"2-edited": {"2-edited/0001_init.sql", "2/0002_pinned.sql"},
	"2-broken": {"1/0001_init.sql", "2/0002_pinned.sql",
		"2-broken/0003_broken.sql"},
	"2-slow": {"1/0001_init.sql", "2/0002_pinned.sql",
		"2-slow/0003_slow.sql"},
}

// schemaFor is what boot applies in that release, "1" when it is empty.
// The sessions tables are Rastrillo's own; a test holds them to the
// shared files.
func schemaFor(release string) (*migrate.Set, error) {
	files, known := releases[cmp.Or(release, "1")]
	if !known {
		return nil, fmt.Errorf("PROBE_RELEASE is %q, which is not a "+
			"release: use 1, 2, 2-edited, 2-broken or 2-slow", release)
	}
	// FromFS reads one directory named migrations, and a release takes
	// its files from several.
	directory := fstest.MapFS{}
	for _, file := range files {
		text, err := shared.Files.ReadFile("migrations/notes/" + file)
		if err != nil {
			return nil, err
		}
		directory["migrations/"+path.Base(file)] = &fstest.MapFile{
			Data: text}
	}
	notes, err := migrate.FromFS(directory, "notes")
	if err != nil {
		return nil, err
	}
	return migrate.Merge(sessions.Schema, notes), nil
}
