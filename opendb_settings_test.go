package rastrillo

import (
	"path/filepath"
	"strings"
	"testing"
)

// Options.Migrations runs outside a transaction, where every PRAGMA works,
// and OpenDB's one connection is the app's until it stops.
func TestNoSettingInAMigrationOutlivesItInOpenDB(t *testing.T) {
	const changes = "PRAGMA synchronous = OFF; PRAGMA busy_timeout = 7; " +
		"PRAGMA ignore_check_constraints = ON; "
	for _, path := range []string{"app.db", ":memory:"} {
		if path != ":memory:" {
			path = filepath.Join(t.TempDir(), path)
		}
		database, err := OpenDB(path, []string{
			"CREATE TABLE IF NOT EXISTS notes (body); " +
				"INSERT INTO notes VALUES ('kept')",
			changes,
			"CREATE TABLE next AS SELECT synchronous AS level, " +
				"ignore_check_constraints AS ignored " +
				"FROM pragma_synchronous, pragma_ignore_check_constraints",
			changes + "ALTER TABLE notes ADD COLUMN body",
		})
		if err != nil {
			t.Fatal(err)
		}
		defer database.Close()
		var body string
		var level, ignored, nextLevel, nextIgnored, timeout int
		if err := database.QueryRow(`SELECT body, synchronous,
				ignore_check_constraints, level, ignored, timeout
			FROM notes, next, pragma_synchronous, pragma_busy_timeout,
				pragma_ignore_check_constraints`).
			Scan(&body, &level, &ignored, &nextLevel, &nextIgnored,
				&timeout); err != nil {
			t.Fatal(err)
		}
		if nextLevel != 1 || nextIgnored != 0 {
			t.Errorf("%s: the next migration had synchronous %d and "+
				"ignore_check_constraints %d, want 1 and 0",
				path, nextLevel, nextIgnored)
		}
		if level != 1 || ignored != 0 || timeout != 5000 {
			t.Errorf("%s: the app has synchronous %d, "+
				"ignore_check_constraints %d and busy_timeout %d, "+
				"want 1, 0 and 5000", path, level, ignored, timeout)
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
	if err != nil || timeout != 30000 {
		t.Errorf("the migration ran with busy_timeout %d, %v; want 30000",
			timeout, err)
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
