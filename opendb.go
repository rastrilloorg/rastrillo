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
// A transaction begun with Begin or BeginTx takes the write lock as it
// begins (walopen.Writer), unless sql.TxOptions says it only reads. BEGIN
// run as SQL does not.
//
// Foreign keys are off, unlike in db.Open, which new apps use. With them
// on, DROP TABLE deletes the table's rows first, so a table rebuild in
// Options.Migrations would fire ON DELETE CASCADE and empty the tables
// that point at it. migrate.Apply turns them off around a rebuild;
// Options.Migrations runs plain SQL and does not.
func OpenDB(path string, migrations []string) (*sql.DB, error) {
	return openDB(Options{DBPath: path, Migrations: migrations})
}

// lockWait is how long, in milliseconds, one of Options.Migrations waits
// for a lock, where the app waits 5 seconds: another start may be in the
// middle of a long migration. It is not a round number, so that runMigrations
// can tell it from a busy_timeout that a migration set.
const lockWait = 30_001

// openDB opens what the options that concern the database ask for.
func openDB(options Options) (*sql.DB, error) {
	checkconfig.Guard("rastrillo.OpenDB")
	synchronous := "NORMAL"
	if options.DurableCommits {
		synchronous = "FULL"
	}
	path := capturemode.DBPath(options.DBPath)
	dsn := walopen.DSN(path,
		"_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)"+
			"&_pragma=synchronous("+synchronous+")", options.Logger)
	if err := walopen.Create(dsn); err != nil {
		return nil, fmt.Errorf("create the database: %w", err)
	}
	db, err := sql.Open("sqlite", walopen.Writer(dsn))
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

	if err := runMigrations(db, options.Migrations); err != nil {
		db.Close()
		return nil, err
	}
	return db, nil
}

// runMigrations leaves what a migration sets with a PRAGMA on the app's
// connection. These run at every start, and that is how an app turns its
// foreign keys on.
func runMigrations(db *sql.DB, migrations []string) error {
	var usual, now int
	err := db.QueryRow("PRAGMA busy_timeout").Scan(&usual)
	if err != nil {
		return err
	}
	if err := setBusyTimeout(db, lockWait); err != nil {
		return err
	}
	for index, migration := range migrations {
		err := zerobyte.Refuse(migration)
		if err == nil {
			_, err = db.Exec(migration)
		}
		if walopen.Locked(err) {
			err = fmt.Errorf("another process holds the database's write "+
				"lock. Wait until it is done, or stop it, and start this "+
				"app again: %w", err)
		}
		if err != nil && !isDuplicateColumn(err) {
			return fmt.Errorf("migration %d: %w", index, err)
		}
	}
	err = db.QueryRow("PRAGMA busy_timeout").Scan(&now)
	if err != nil {
		return err
	}
	if now != lockWait {
		return nil // a migration chose its own, and that stays
	}
	return setBusyTimeout(db, usual)
}

func setBusyTimeout(db *sql.DB, milliseconds int) error {
	_, err := db.Exec(fmt.Sprintf("PRAGMA busy_timeout = %d", milliseconds))
	return err
}

// isDuplicateColumn matches the one class of migration error the family
// convention treats as success: an additive ALTER TABLE ... ADD COLUMN
// re-run against a database that already has it.
func isDuplicateColumn(err error) bool {
	return strings.Contains(err.Error(), "duplicate column")
}
