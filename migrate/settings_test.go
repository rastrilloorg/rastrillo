package migrate

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
)

// changed sets nothing back. synchronous and foreign_keys do nothing in a
// transaction, so it ends the one Apply began and starts another.
const changed = "COMMIT; PRAGMA busy_timeout = 7; PRAGMA synchronous = OFF; " +
	"PRAGMA foreign_keys = OFF; PRAGMA ignore_check_constraints = ON; " +
	"PRAGMA legacy_alter_table = ON; PRAGMA recursive_triggers = ON; " +
	"PRAGMA case_sensitive_like = ON; PRAGMA temp_store = MEMORY; " +
	"PRAGMA trusted_schema = OFF; BEGIN IMMEDIATE; "

type settingsQuerier interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

func settingsOf(t *testing.T, conn settingsQuerier) (all string) {
	t.Helper()
	err := conn.QueryRowContext(t.Context(), `SELECT
		'busy_timeout ' || (SELECT timeout FROM pragma_busy_timeout) ||
		', synchronous ' || (SELECT * FROM pragma_synchronous) ||
		', foreign_keys ' || (SELECT * FROM pragma_foreign_keys) ||
		', ignore_check_constraints ' ||
			(SELECT * FROM pragma_ignore_check_constraints) ||
		', legacy_alter_table ' ||
			(SELECT * FROM pragma_legacy_alter_table) ||
		', recursive_triggers ' ||
			(SELECT * FROM pragma_recursive_triggers) ||
		', case_sensitive_like ' || ('a' NOT LIKE 'A') ||
		', temp_store ' || (SELECT * FROM pragma_temp_store) ||
		', trusted_schema ' || (SELECT * FROM pragma_trusted_schema)`).
		Scan(&all)
	if err != nil {
		t.Fatal(err)
	}
	return all
}

// A setting stays on a connection until it closes, and the writer is open
// for as long as the app runs: one "busy_timeout = 0" in a migration made
// the app's writes fail at the first lock they met.
func TestNoSettingThatAMigrationChangesOutlivesIt(t *testing.T) {
	inGo := func(ctx context.Context, conn Tx) error {
		_, err := conn.ExecContext(ctx, changed)
		return err
	}
	stores := map[string]string{
		"file":   filepath.Join(t.TempDir(), "app.db"),
		"memory": ":memory:",
	}
	for store, path := range stores {
		for name, first := range map[string]Migration{
			"SQL":    {SQL: changed + "CREATE TABLE notes (body);"},
			"Go":     {Fn: inGo},
			"failed": {SQL: changed + "CREATE TABLE broken;"},
			"rebuild": {SQL: changed + "CREATE TABLE old (body); " +
				"ALTER TABLE old RENAME TO new;"},
			"without its transaction": {SQL: changed + "COMMIT;"},
		} {
			t.Run(store+"/"+name, func(t *testing.T) {
				if path != ":memory:" {
					path = filepath.Join(t.TempDir(), "app.db")
				}
				app := openPool(t, path)
				before := settingsOf(t, app.Writer())
				var next string
				first.ID = "0001_first"
				_, err := Apply(t.Context(), app, set("app", first,
					Migration{ID: "0002_next",
						Fn: func(_ context.Context, conn Tx) error {
							next = settingsOf(t, conn)
							return nil
						}}))
				fails := name == "failed" || name == "without its transaction"
				if (err != nil) != fails {
					t.Fatalf("Apply: %v", err)
				}
				if !fails && next != before {
					t.Errorf("the next migration ran with\n%s\nwant\n%s",
						next, before)
				}
				if after := settingsOf(t, app.Writer()); after != before {
					t.Errorf("the app goes on with\n%s\nwant\n%s",
						after, before)
				}
			})
		}
	}
}

// skill/data.md says to set secure_delete on the writer, where it stays.
// A new connection knows nothing of what the app set on the one before.
func TestASettingTheAppMadeItselfOutlivesTheMigrations(t *testing.T) {
	app := openPool(t, filepath.Join(t.TempDir(), "app.db"))
	if _, err := app.Writer().Exec("PRAGMA secure_delete = ON; " +
		"PRAGMA cache_size = -1234"); err != nil {
		t.Fatal(err)
	}
	if _, err := Apply(t.Context(), app, set("app",
		Migration{ID: "0001_init", SQL: raceInit})); err != nil {
		t.Fatal(err)
	}
	var secure, cache int
	if err := app.Writer().QueryRow(`SELECT secure_delete, cache_size
		FROM pragma_secure_delete, pragma_cache_size`).
		Scan(&secure, &cache); err != nil {
		t.Fatal(err)
	}
	if secure != 1 || cache != -1234 {
		t.Errorf("secure_delete %d, cache_size %d; want 1 and -1234",
			secure, cache)
	}
}

func TestADatabaseInMemoryKeepsItsTables(t *testing.T) {
	app := openPool(t, ":memory:")
	if _, err := Apply(t.Context(), app, set("app",
		Migration{ID: "0001_init", SQL: raceInit},
		Migration{ID: "0002_row", SQL: "INSERT INTO notes VALUES (7);"},
	)); err != nil {
		t.Fatal(err)
	}
	var id int
	err := app.Writer().QueryRow("SELECT id FROM notes").Scan(&id)
	if err != nil || id != 7 {
		t.Errorf("read %d, %v; want the row", id, err)
	}
}
