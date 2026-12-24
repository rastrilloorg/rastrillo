package migrate

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"path/filepath"
	"strings"
	"testing"
)

// watched is a SQLite connection that calls before with each statement
// just ahead of running it. That is where a test puts another instance's
// work, so a race happens in the order the test names and never by luck.
type watched struct {
	driver.Conn
	before func(statement string)
}

func (conn watched) ExecContext(
	ctx context.Context, query string, args []driver.NamedValue,
) (driver.Result, error) {
	conn.before(query)
	return conn.Conn.(driver.ExecerContext).ExecContext(ctx, query, args)
}

func (conn watched) QueryContext(
	ctx context.Context, query string, args []driver.NamedValue,
) (driver.Rows, error) {
	conn.before(query)
	return conn.Conn.(driver.QueryerContext).QueryContext(ctx, query, args)
}

// watcher opens watched connections to path.
type watcher struct {
	sqlite driver.Driver
	path   string
	before func(statement string)
}

func (from watcher) Driver() driver.Driver { return from.sqlite }

func (from watcher) Connect(context.Context) (driver.Conn, error) {
	conn, err := from.sqlite.Open(from.path +
		"?_pragma=busy_timeout(5000)&_pragma=foreign_keys(ON)")
	return watched{Conn: conn, before: from.before}, err
}

func openWatched(
	t *testing.T, path string, before func(statement string),
) WriterSource {
	t.Helper()
	plain, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer plain.Close()
	writer := sql.OpenDB(watcher{plain.Driver(), path, before})
	writer.SetMaxOpenConns(1)
	t.Cleanup(func() { writer.Close() })
	return Pool(writer)
}

// applyAround starts loser, and applies the whole of winner from another
// instance straight after loser first reads the ledger, before its next
// statement.
func applyAround(
	t *testing.T, path string, winner, loser *Set,
) (Result, error) {
	t.Helper()
	first := openInstance(t, path)
	read, done := false, false
	second := openWatched(t, path, func(statement string) {
		if read && !done {
			done = true
			if _, err := Apply(t.Context(), first, winner); err != nil {
				t.Errorf("the first instance: %v", err)
			}
		}
		read = read || strings.HasPrefix(statement, "SELECT id, checksum")
	})
	res, err := Apply(t.Context(), second, loser)
	if !done {
		t.Fatal("the first instance never ran")
	}
	return res, err
}

// The two migrations make the same tables and different rows, so a look
// at the schema says they agree. Only the checksum can tell them apart.
func TestARivalThatSeedsDifferentRowsBeforeAdoptionIsRefused(t *testing.T) {
	path := filepath.Join(t.TempDir(), "app.db")
	const table = "CREATE TABLE plans (name TEXT);"
	loser := set("app", Migration{ID: "0001_plans",
		SQL: table + "INSERT INTO plans VALUES ('gold');"})
	raced, racedErr := applyAround(t, path,
		set("app", Migration{ID: "0001_plans",
			SQL: table + "INSERT INTO plans VALUES ('silver');"}),
		loser)

	_, laterErr := Apply(t.Context(), openInstance(t, path), loser)
	if laterErr == nil ||
		!strings.Contains(laterErr.Error(), "app/0001_plans") {
		t.Fatalf("started later: %v, want a refusal naming the migration",
			laterErr)
	}
	if racedErr == nil {
		t.Fatalf("lost the race: no error and %+v, want: %v", raced, laterErr)
	}
	if racedErr.Error() != laterErr.Error() {
		t.Errorf("lost the race: %v\nstarted later: %v\nwant the same error",
			racedErr, laterErr)
	}
}

// An instance that is part way through a new database leaves tables and
// ledger rows. Taking those tables for a database from before migrations
// refuses a healthy start.
func TestARivalPartWayThroughANewDatabaseIsCarriedOn(t *testing.T) {
	notes := Migration{ID: "0001_notes", SQL: "CREATE TABLE notes (body);"}
	tags := Migration{ID: "0002_tags", SQL: "CREATE TABLE tags (name);"}
	res, err := applyAround(t, filepath.Join(t.TempDir(), "app.db"),
		set("app", notes), set("app", notes, tags))
	if err != nil {
		t.Fatal(err)
	}
	if res.Adopted || res.Skipped != 1 ||
		len(res.Applied) != 1 || res.Applied[0] != "app/0002_tags" {
		t.Errorf("got %+v, want 0001_notes skipped and 0002_tags applied", res)
	}
}

// If another instance could write between the look at the schema and the
// stamp, the stamp would record a schema that is no longer there.
func TestAdoptionHoldsTheWriteLockUntilItHasStamped(t *testing.T) {
	path := filepath.Join(t.TempDir(), "app.db")
	rival := openInstance(t, path).Writer()
	if _, err := rival.Exec(legacy + "PRAGMA busy_timeout=0;"); err != nil {
		t.Fatal(err)
	}
	looks, stamped := 0, false
	app := openWatched(t, path, func(statement string) {
		stamping := strings.HasPrefix(statement, "INSERT OR IGNORE")
		looking := strings.HasPrefix(statement, "PRAGMA table_info")
		// Apply looks again after it has let the lock go, to report
		// tables with no declaration.
		if stamped || !stamping && !looking {
			return
		}
		looks, stamped = looks+1, stamping
		_, err := rival.Exec("CREATE TABLE late (n); DROP TABLE late;")
		if err == nil || !strings.Contains(err.Error(), "locked") {
			t.Errorf("another instance writing just before %q got %v, "+
				"want the database locked", statement, err)
		}
	})
	res, err := Apply(t.Context(), app,
		set("sessions", Migration{ID: "0001_init", SQL: legacy}))
	if err != nil {
		t.Fatal(err)
	}
	if !res.Adopted || res.Skipped != 1 || !stamped || looks < 2 {
		t.Errorf("got %+v after %d looks, want the database adopted",
			res, looks)
	}
}

// The row a migration writes for itself used to clash with the
// framework's: the work was rolled back at every start, and the app ran
// without it. The framework's row must win, or the next start would
// compare the file with whatever checksum the migration made up.
func TestAMigrationThatWritesItsOwnLedgerRowRunsOnce(t *testing.T) {
	const notes = "CREATE TABLE notes (body); " +
		"INSERT INTO notes VALUES ('one'); "
	const row = "INTO rastrillo_migrations VALUES " +
		"('app/0001_notes', 'then', 'mine');"
	inGo := func(ctx context.Context, conn Tx) error {
		_, err := conn.ExecContext(ctx, notes+"INSERT "+row)
		return err
	}
	for name, migration := range map[string]Migration{
		"SQL":              {SQL: notes + "INSERT " + row},
		"INSERT OR IGNORE": {SQL: notes + "INSERT OR IGNORE " + row},
		"Go":               {Fn: inGo},
		"rebuild": {SQL: notes + "INSERT " + row +
			"CREATE TABLE next (body, tag);" +
			"INSERT INTO next SELECT body, 'x' FROM notes;" +
			"DROP TABLE notes; ALTER TABLE next RENAME TO notes;"},
	} {
		t.Run(name, func(t *testing.T) {
			app := openInstance(t, filepath.Join(t.TempDir(), "app.db"))
			migration.ID = "0001_notes"
			first, err := Apply(t.Context(), app, set("app", migration))
			if err != nil || len(first.Applied) != 1 {
				t.Fatalf("first start: %+v, %v; want it applied", first, err)
			}
			second, err := Apply(t.Context(), app, set("app", migration))
			if err != nil || second.Skipped != 1 || second.Adopted {
				t.Fatalf("second start: %+v, %v; want it skipped",
					second, err)
			}
			var bodies int
			var appliedAt, checksum string
			if err := app.Writer().QueryRow("SELECT "+
				"(SELECT count(*) FROM notes), applied_at, checksum "+
				"FROM rastrillo_migrations").
				Scan(&bodies, &appliedAt, &checksum); err != nil {
				t.Fatal(err)
			}
			if bodies != 1 || appliedAt == "then" ||
				checksum != Checksum(migration.SQL) {
				t.Errorf("%d notes, applied_at %q, checksum %q; want one "+
					"note and the framework's own row",
					bodies, appliedAt, checksum)
			}
		})
	}
}

// An app may put a trigger on the ledger. When that trigger fails, the
// migration is not to blame, and the author needs SQLite's error. ON
// CONFLICT FAIL leaves the ledger row in place until the rollback, so the
// row being there proves nothing about who wrote it.
func TestATriggerThatFailsOnTheLedgerIsReportedAsItIs(t *testing.T) {
	for _, column := range []string{"UNIQUE", "UNIQUE ON CONFLICT FAIL"} {
		t.Run(column, func(t *testing.T) {
			app := openInstance(t, filepath.Join(t.TempDir(), "app.db"))
			_, err := Apply(t.Context(), app, set("app",
				Migration{ID: "0001_audit", SQL: "CREATE TABLE audit (only " +
					column + ");" +
					"CREATE TRIGGER once AFTER INSERT ON rastrillo_migrations" +
					" BEGIN INSERT INTO audit VALUES ('x'); END;"},
				Migration{ID: "0002_notes", SQL: "CREATE TABLE notes (body);"}))
			const want = "migrate: app/0002_notes: constraint failed: " +
				"UNIQUE constraint failed: audit.only"
			if err == nil || !strings.HasPrefix(err.Error(), want) {
				t.Errorf("error = %v, want %q", err, want)
			}
		})
	}
}

// A caller may recover, and the pool then gets back its one writer. With
// the transaction still open, nothing could write until a restart.
func TestAPanicUnderTheWriteLockLetsTheLockGo(t *testing.T) {
	path := filepath.Join(t.TempDir(), "app.db")
	conn, err := openInstance(t, path).Writer().Conn(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	func() {
		defer func() {
			if recovered := recover(); recovered != "boom" {
				t.Errorf("recovered %v, want boom", recovered)
			}
		}()
		err := underWriteLock(t.Context(), conn, func() error {
			panic("boom")
		})
		t.Errorf("returned %v, want the panic to carry on", err)
	}()
	if _, err := openInstance(t, path).Writer().Exec(
		"PRAGMA busy_timeout=0; BEGIN IMMEDIATE; ROLLBACK;"); err != nil {
		t.Errorf("a second connection cannot take the write lock: %v", err)
	}
	if _, err := conn.ExecContext(t.Context(),
		"BEGIN IMMEDIATE; ROLLBACK;"); err != nil {
		t.Errorf("the same connection cannot take it again: %v", err)
	}
}
