package migrate

import (
	"errors"
	"fmt"
	"io/fs"
	"path"
	"regexp"
	"sort"
	"strings"

	"amadan.net/rastrillo/rastrillo/dialect"
)

// fileName is the only shape FromFS accepts: four digits, underscore,
// a lowercase name. schema.sql is excluded by not matching, which is
// how the accumulated snapshot lives beside the migrations it
// summarises without ever being applied.
var fileName = regexp.MustCompile(`^\d{4}_[a-z0-9_]+\.sql$`)

// FromFS reads a package's migrations/*.sql, in the order of their
// numbers. Those are for SQLite. migrations/mysql/*.sql and
// migrations/postgres/*.sql are the same package's files for the others,
// where a package has them; embed the whole directory. An app needs only
// the files of the database it uses: see Set.On. What is wrong with the
// others is an error only on their database. A package without the
// directory has no migrations, which is not an error: an app that embeds
// too little finds out from its first query.
func FromFS(fsys fs.FS, namespace string) (*Set, error) {
	set := &Set{namespace: namespace}
	for on, pattern := range map[dialect.Dialect]string{
		dialect.SQLite:   "migrations/*.sql",
		dialect.MySQL:    "migrations/mysql/*.sql",
		dialect.Postgres: "migrations/postgres/*.sql",
	} {
		find := fs.Glob
		if on != dialect.SQLite {
			find = findFiles
		}
		entries, err := find(fsys, pattern)
		var read []Migration
		if err == nil {
			read, err = readFiles(fsys, entries, namespace)
		}
		if err != nil && on == dialect.SQLite {
			return nil, err
		}
		if on == dialect.SQLite && len(entries) == 0 {
			set.unlisted = unlisted(fsys, pattern)
		}
		set.unread[on] = err
		set.add(on, read...)
	}
	return set, nil
}

// unlisted is why Glob found nothing of pattern, if there was a reason.
func unlisted(fsys fs.FS, pattern string) error {
	found, err := findFiles(fsys, pattern)
	if err == nil && len(found) > 0 {
		err = errors.New("migrate: migrations/ could not be read at first")
	}
	return err
}

// findFiles is fs.Glob for files in one directory, except that Glob says
// nothing of one that cannot be read.
func findFiles(fsys fs.FS, pattern string) (found []string, err error) {
	directory, base := path.Split(pattern)
	entries, err := fs.ReadDir(fsys, path.Clean(directory))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	for _, entry := range entries {
		if ok, _ := path.Match(base, entry.Name()); ok {
			found = append(found, directory+entry.Name())
		}
	}
	return found, err
}

func readFiles(
	fsys fs.FS, entries []string, namespace string,
) ([]Migration, error) {
	sort.Strings(entries)
	var read []Migration
	seen := map[string]bool{}
	for _, entry := range entries {
		base := path.Base(entry)
		if base == "schema.sql" {
			continue
		}
		if !fileName.MatchString(base) {
			return nil, fmt.Errorf(
				"migrate: %s/%s: name must be NNNN_name.sql", namespace, base)
		}
		body, err := fs.ReadFile(fsys, entry)
		if err != nil {
			return nil, err
		}
		id := strings.TrimSuffix(base, ".sql")
		if seen[id] {
			return nil, fmt.Errorf(
				"migrate: %s/%s: duplicate migration id", namespace, id)
		}
		seen[id] = true
		read = append(read, Migration{ID: id, SQL: string(body),
			PostAdoption: postAdoption(string(body))})
	}
	return read, nil
}
