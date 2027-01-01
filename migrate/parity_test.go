package migrate_test

import (
	"cmp"
	"context"
	"database/sql"
	"fmt"
	"slices"
	"strings"
	"testing"

	"amadan.net/rastrillo/rastrillo/dialect"
	"amadan.net/rastrillo/rastrillo/internal/servertest"
	"amadan.net/rastrillo/rastrillo/migrate"
	"amadan.net/rastrillo/rastrillo/outbox"
	"amadan.net/rastrillo/rastrillo/ratelimit"
	"amadan.net/rastrillo/rastrillo/sessions"
)

// serverPackages is each package that works on MySQL and Postgres.
var serverPackages = map[string]*migrate.Set{
	"outbox":    outbox.Schema,
	"ratelimit": ratelimit.Schema,
	"sessions":  sessions.Schema,
}

// onlyOnServers is what a server has and SQLite does not: a key for the
// tables that have only a rowid there, and indexes that spare a server locks.
var onlyOnServers = []string{
	"rastrillo_sessions index rastrillo_sessions_expires " +
		"unique=false [expires_at]",
	"rastrillo_sessions index rastrillo_sessions_subject " +
		"unique=false [subject]",
	"rastrillo_ratelimit_hits.id key=1 required=true",
}

// A package's baseline for a server makes what its SQLite migrations have
// made one after another: the same tables, columns, keys and indexes.
func TestServersGetTheTablesSQLiteHas(t *testing.T) {
	sets := map[string]*migrate.Set{"all of them": merged(serverPackages)}
	for name, set := range serverPackages {
		sets[name] = set
	}
	for name, set := range sets {
		t.Run(name, func(t *testing.T) {
			servertest.Each(t, func(t *testing.T, database *sql.DB) {
				on, err := dialect.Of(database)
				if err != nil {
					t.Fatal(err)
				}
				want := shapes(t, openLite(t), set, on)
				if on == dialect.MySQL {
					want = withoutPartial(want)
				}
				got := shapes(t, database, set, on)
				if on != dialect.SQLite {
					for _, line := range onlyOnServers {
						if name == "all of them" &&
							!slices.Contains(got, line) {
							t.Errorf("there is no %s", line)
						}
					}
					got = slices.DeleteFunc(got, func(line string) bool {
						return slices.Contains(onlyOnServers, line)
					})
				}
				if !slices.Equal(got, want) {
					t.Errorf("%s has\n%s\nwant\n%s", on,
						strings.Join(got, "\n"), strings.Join(want, "\n"))
				}
			})
		})
	}
}

// withoutPartial puts state first in the outbox's partial indexes, which
// MySQL cannot have.
func withoutPartial(lines []string) []string {
	for index, line := range lines {
		if strings.HasPrefix(line, "rastrillo_outbox index") &&
			strings.Contains(line, "unique=false") {
			lines[index] = strings.Replace(line, "[", "[state ", 1)
		}
	}
	return lines
}

func merged(sets map[string]*migrate.Set) *migrate.Set {
	names := make([]string, 0, len(sets))
	for name := range sets {
		names = append(names, name)
	}
	slices.Sort(names)
	ordered := make([]*migrate.Set, 0, len(sets))
	for _, name := range names {
		ordered = append(ordered, sets[name])
	}
	return migrate.Merge(ordered...)
}

// shapes migrates database and writes its tables out a line for each
// column and index, under the names they have on named. Types and defaults
// are left out: no two of the databases spell them the same way.
func shapes(
	t *testing.T, database *sql.DB, set *migrate.Set, named dialect.Dialect,
) (lines []string) {
	t.Helper()
	ctx := context.Background()
	if _, err := migrate.Apply(ctx, migrate.Pool(database), set); err != nil {
		t.Fatal(err)
	}
	on, err := dialect.Of(database)
	if err != nil {
		t.Fatal(err)
	}
	snapshot, err := migrate.ReadOn(ctx, database, on)
	if err != nil {
		t.Fatal(err)
	}
	for _, table := range snapshot.Tables {
		if table.Name == "rastrillo_migrations" ||
			table.Name == "rastrillo_migration_steps" ||
			table.Name == "rastrillo_locks" {
			continue
		}
		name := named.Table(table.Name)
		for _, column := range table.Columns {
			// SQLite lets a text key be null unless told otherwise.
			lines = append(lines, fmt.Sprintf("%s.%s key=%d required=%t",
				name, column.Name, column.PK, column.NotNull || column.PK > 0))
		}
		for _, index := range table.Indexes {
			lines = append(lines, fmt.Sprintf("%s index %s unique=%t %v",
				name, named.Table(index.Name), index.Unique, index.Columns))
		}
	}
	slices.SortFunc(lines, cmp.Compare)
	return lines
}

func openLite(t *testing.T) *sql.DB {
	t.Helper()
	database, err := sql.Open("sqlite", "file:"+t.TempDir()+"/want.db")
	if err != nil {
		t.Fatal(err)
	}
	database.SetMaxOpenConns(1)
	t.Cleanup(func() { database.Close() })
	return database
}
