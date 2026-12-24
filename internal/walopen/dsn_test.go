package walopen_test

import (
	"bytes"
	"database/sql"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"amadan.net/rastrillo/rastrillo"
)

// openAt opens and closes base in a directory that holds a database at
// each name in there, both ways and by a relative path as well. It
// returns the files left each time and all that was logged.
func openAt(
	t *testing.T, base string, there ...string,
) (left map[string][]string, logged string) {
	t.Helper()
	var log bytes.Buffer
	before := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&log, nil)))
	defer slog.SetDefault(before)
	left = map[string][]string{}
	for name, open := range openers {
		for _, absolute := range []bool{false, true} {
			dir := t.TempDir()
			t.Chdir(dir)
			for _, file := range there {
				newDatabase(t, filepath.Join(dir, file))
			}
			path, opener := base, name
			if absolute {
				path, opener = filepath.Join(dir, base), name+", absolute"
			}
			closeOpened, err := open(path)
			if err != nil {
				t.Fatalf("%s(%q): %v", opener, path, err)
			}
			if err := closeOpened(); err != nil {
				t.Fatal(err)
			}
			left[opener] = filesIn(t, dir)
		}
	}
	return left, log.String()
}

func newDatabase(t *testing.T, path string) {
	t.Helper()
	database, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "new.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	// VACUUM INTO takes the name as SQL text, so no "?" is cut from it.
	_, err = database.Exec("CREATE TABLE notes (body TEXT); VACUUM INTO ?",
		path)
	if err != nil {
		t.Fatal(err)
	}
}

func filesIn(t *testing.T, dir string) (names []string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		names = append(names, entry.Name())
	}
	return names
}

// The driver takes what follows a "?" for options, so two databases whose
// names differ only there were one file.
func TestAQuestionMarkInANewPathIsPartOfTheName(t *testing.T) {
	name := "a?b #50%25 é.db"
	for _, there := range [][]string{nil, {name}, {"a", name}} {
		want := slices.Clone(there)
		if there == nil {
			want = []string{name}
		}
		left, logged := openAt(t, name, there...)
		for opener, files := range left {
			if !slices.Equal(files, want) {
				t.Errorf("%s with %q there: files %q, want %q",
					opener, there, files, want)
			}
		}
		if logged != "" {
			t.Errorf("with %q there, logged %s", there, logged)
		}
	}
}

// An app that has run with such a path has its data under the cut name,
// and would start empty under the full one.
func TestADatabaseUnderTheCutNameIsStillOpened(t *testing.T) {
	left, logged := openAt(t, "a?b.db", "a")
	for opener, files := range left {
		if !slices.Equal(files, []string{"a"}) {
			t.Errorf("%s: files %q, want only the old one", opener, files)
		}
	}
	if strings.Count(logged, "level=WARN") != len(left) ||
		!strings.Contains(logged, "path=a?b.db") ||
		!strings.Contains(logged, "opened=a\n") {
		t.Errorf("logged %s\nwant one warning for each, with the path "+
			"and the file opened", logged)
	}
}

// Options in a path were run together with Rastrillo's own, and the busy
// timeout was lost.
func TestOptionsInAPathKeepTheBusyTimeout(t *testing.T) {
	dir := t.TempDir()
	newDatabase(t, filepath.Join(dir, "app.db"))
	for _, path := range []string{
		filepath.Join(dir, "app.db") + "?_pragma=cache_size(-1234)",
		"file:" + filepath.Join(dir, "app.db") +
			"?mode=rw&_pragma=cache_size(-1234)",
		":memory:?_pragma=cache_size(-1234)",
	} {
		database, err := rastrillo.OpenDB(path, nil)
		if err != nil {
			t.Errorf("%s: %v", path, err)
			continue
		}
		var timeout, cache int
		err = database.QueryRow(`SELECT timeout, cache_size
			FROM pragma_busy_timeout, pragma_cache_size`).
			Scan(&timeout, &cache)
		if err != nil || timeout != 5000 || cache != -1234 {
			t.Errorf("%s: busy_timeout %d, cache_size %d (%v), "+
				"want 5000 and -1234", path, timeout, cache, err)
		}
		if err := database.Close(); err != nil {
			t.Error(err)
		}
	}
	if left := filesIn(t, dir); !slices.Equal(left, []string{"app.db"}) {
		t.Errorf("files %q, want only app.db", left)
	}
}
