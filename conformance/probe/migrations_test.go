package main

import (
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"amadan.net/rastrillo/rastrillo/db"
	"amadan.net/rastrillo/rastrillo/sessions"
	"amadan.net/rastrillo/spec/shared"
)

// The app gets the sessions tables from the package, so only this test
// says that they are the ones every port shares.
func TestTheSessionsTablesAreTheSharedOnes(t *testing.T) {
	entries, err := shared.Files.ReadDir("migrations/sessions")
	if err != nil {
		t.Fatal(err)
	}
	migrations := sessions.Schema.All()
	if len(migrations) != len(entries) {
		t.Fatalf("%d migrations, and %d shared files",
			len(migrations), len(entries))
	}
	for index, entry := range entries {
		text, err := shared.Files.ReadFile(
			"migrations/sessions/" + entry.Name())
		if err != nil {
			t.Fatal(err)
		}
		id := "sessions/" + strings.TrimSuffix(entry.Name(), ".sql")
		if migrations[index].ID != id ||
			migrations[index].SQL != string(text) {
			t.Errorf("%s is not the shared %s", migrations[index].ID, id)
		}
	}
}

// RUN-6: SQLite would read what follows the "?" as options.
func TestADatabasePathMayHoldAQuestionMark(t *testing.T) {
	directory := t.TempDir()
	database := openDatabase(t, filepath.Join(directory, "a?b.db"))
	if err := release(database, "1"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(directory, "a?b.db")); err != nil {
		t.Errorf("no file with the name that was asked for: %v", err)
	}
}

func release(database *db.DB, name string) error {
	_, err := New(database, origin, name, slog.New(slog.DiscardHandler))
	return err
}

func ledger(t *testing.T, database *db.DB) string {
	t.Helper()
	rows, err := database.Writer().Query(
		"SELECT id FROM rastrillo_migrations ORDER BY rowid")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			t.Fatal(err)
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return strings.Join(ids, " ")
}

const (
	inRelease1 = "sessions/0001_init sessions/0002_parent notes/0001_init"
	inRelease2 = inRelease1 + " notes/0002_pinned"
)

// The releases take turns on one database, as deploys and a rollback do.
func TestEachReleaseCarriesOnFromTheLast(t *testing.T) {
	database := openDatabase(t, filepath.Join(t.TempDir(), "probe.db"))
	for _, start := range []struct{ release, fault, ledger string }{
		{"1", "", inRelease1},
		{"2-broken", "notes/0003_broken", inRelease2},
		{"2", "", inRelease2},
		{"1", "", inRelease2},
		{"2-edited", "notes/0001_init", inRelease2},
		{"3", "PROBE_RELEASE", inRelease2},
		{"2-slow", "", inRelease2 + " notes/0003_slow"},
	} {
		err := release(database, start.release)
		if start.fault == "" && err != nil {
			t.Fatalf("release %s does not start: %v", start.release, err)
		}
		if start.fault != "" && (err == nil ||
			!strings.Contains(err.Error(), start.fault)) {
			t.Errorf("release %s says %v, and nothing of %s",
				start.release, err, start.fault)
		}
		if got := ledger(t, database); got != start.ledger {
			t.Errorf("after release %s the ledger has %s, want %s",
				start.release, got, start.ledger)
		}
	}
	probe := &probe{t: t, database: database}
	if got := probe.count("SELECT count(*) FROM slow_rows"); got != 500000 {
		t.Errorf("release 2-slow left %d rows, want 500000", got)
	}
}
