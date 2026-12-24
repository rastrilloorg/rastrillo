package rastrillo

import (
	"path/filepath"
	"strings"
	"testing"
)

// These run at every start, on the app's one connection, and that is how an
// app without package db turns its foreign keys on.
func TestASettingInOptionsMigrationsHoldsForTheApp(t *testing.T) {
	path := filepath.Join(t.TempDir(), "app.db")
	for name, test := range map[string]struct {
		pragma      string
		keys, waits int
	}{
		"foreign keys": {"PRAGMA foreign_keys = ON", 1, 5000},
		"busy timeout": {"PRAGMA busy_timeout = 7", 0, 7},
		"none":         {"SELECT 1", 0, 5000},
	} {
		database, err := OpenDB(path, []string{test.pragma,
			"CREATE TABLE IF NOT EXISTS notes (body)"})
		if err != nil {
			t.Fatal(err)
		}
		defer database.Close()
		var keys, waits int
		if err := database.QueryRow(`SELECT foreign_keys, timeout
			FROM pragma_foreign_keys, pragma_busy_timeout`).
			Scan(&keys, &waits); err != nil {
			t.Fatal(err)
		}
		if keys != test.keys || waits != test.waits {
			t.Errorf("%s: the app has foreign_keys %d and busy_timeout %d, "+
				"want %d and %d", name, keys, waits, test.keys, test.waits)
		}
	}
}

// Another start may be in the middle of a migration that takes longer than
// the 5 seconds the app waits for a lock while it runs.
func TestAnOpenDBMigrationWaits30SecondsForALock(t *testing.T) {
	database, err := OpenDB(filepath.Join(t.TempDir(), "app.db"),
		[]string{"CREATE TABLE seen AS SELECT timeout FROM " +
			"pragma_busy_timeout"})
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	var timeout int
	err = database.QueryRow("SELECT timeout FROM seen").Scan(&timeout)
	if err != nil || timeout/1000 != 30 {
		t.Errorf("the migration ran with busy_timeout %d, %v; want 30 "+
			"seconds", timeout, err)
	}
}

func TestOpenDBSaysThatAnotherProcessHoldsTheLock(t *testing.T) {
	path := filepath.Join(t.TempDir(), "app.db")
	holder, err := OpenDB(path, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer holder.Close()
	if _, err := holder.Exec("BEGIN IMMEDIATE"); err != nil {
		t.Fatal(err)
	}
	// The migration turns the wait off, so that this test has none.
	_, err = OpenDB(path, []string{
		"PRAGMA busy_timeout = 0; CREATE TABLE notes (body)"})
	if err == nil || !strings.Contains(err.Error(),
		"migration 0: another process holds the database's write lock") {
		t.Errorf("got %v, want it to name the lock", err)
	}
}
