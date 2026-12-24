package rastrillo

import (
	"database/sql"
	"fmt"
	"strings"

	"amadan.net/rastrillo/rastrillo/internal/capturemode"
	"amadan.net/rastrillo/rastrillo/internal/checkconfig"
	"amadan.net/rastrillo/rastrillo/internal/walopen"
	"amadan.net/rastrillo/rastrillo/internal/zerobyte"
)

// OpenDB applies the SQLite convention the survey found hand-propagated
// repo to repo (design doc §5), with fixes: busy_timeout before WAL (the
// reverse crashes with SQLITE_BUSY under concurrent open), NORMAL sync
// (FULL fsyncs every commit, #234), one connection, an eager ping so the
// file exists from boot, then migrate. Exported so tests and non-Serve
// code need not copy the DSN by hand (the blog's F4). It always opens at
// NORMAL; Serve's openDB honours Options.DurableCommits (#261).
//
// Foreign keys are off, unlike in db.Open, which new apps use. With them
// on, DROP TABLE deletes the table's rows first, so a table rebuild in
// Options.Migrations would fire ON DELETE CASCADE and empty the tables
// that point at it. migrate.Apply turns them off around a rebuild;
// Options.Migrations runs plain SQL and does not.
func OpenDB(path string, migrations []string) (*sql.DB, error) {
	return openDB(Options{DBPath: path, Migrations: migrations})
}

// openDB opens what the options that concern the database ask for.
func openDB(options Options) (*sql.DB, error) {
	checkconfig.Guard("rastrillo.OpenDB")
	synchronous := "NORMAL"
	if options.DurableCommits {
		synchronous = "FULL"
	}
	path := capturemode.DBPath(options.DBPath)
	db, err := sql.Open("sqlite", walopen.DSN(path,
		"_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)"+
			"&_pragma=synchronous("+synchronous+")", options.Logger))
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)

	// database/sql's Open is lazy — it never touches the driver, so with
	// zero migrations the file would never materialize. A hibernate
	// route's activator starts replicating this path from boot, so a
	// zero-migration app must still create it: Ping forces the
	// connection open now, at boot, instead of on the first request.
	if err := walopen.Ping(db); err != nil {
		db.Close()
		return nil, fmt.Errorf("ping %s: %w", path, err)
	}

	for index, migration := range options.Migrations {
		err := zerobyte.Refuse(migration)
		if err == nil {
			_, err = db.Exec(migration)
		}
		if err != nil {
			if isDuplicateColumn(err) {
				continue
			}
			db.Close()
			return nil, fmt.Errorf("migration %d: %w", index, err)
		}
	}
	return db, nil
}

// isDuplicateColumn matches the one class of migration error the family
// convention treats as success: an additive ALTER TABLE ... ADD COLUMN
// re-run against a database that already has it.
func isDuplicateColumn(err error) bool {
	return strings.Contains(err.Error(), "duplicate column")
}
