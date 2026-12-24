package rastrillo

import (
	"context"
	"database/sql"
	"fmt"
	"strings"

	"amadan.net/rastrillo/rastrillo/internal/capturemode"
	"amadan.net/rastrillo/rastrillo/internal/checkconfig"
	"amadan.net/rastrillo/rastrillo/internal/sqlitesettings"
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
	dsn := walopen.DSN(path,
		"_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)"+
			"&_pragma=synchronous("+synchronous+")", options.Logger)
	if err := walopen.Create(dsn); err != nil {
		return nil, fmt.Errorf("create the database: %w", err)
	}
	db, err := sql.Open("sqlite", dsn)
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

	if len(options.Migrations) > 0 {
		err := runMigrations(context.Background(), db, options.Migrations)
		if err != nil {
			db.Close()
			return nil, err
		}
	}
	return db, nil
}

// runMigrations runs each of migrations on the one connection of pool, and
// lets no setting that one of them changes reach the next or the app.
func runMigrations(
	ctx context.Context, pool *sql.DB, migrations []string,
) error {
	conn, err := pool.Conn(ctx)
	if err != nil {
		return err
	}
	defer func() { conn.Close() }()
	before, err := sqlitesettings.Read(ctx, conn)
	if err != nil {
		return err
	}
	for index, migration := range migrations {
		failure := runMigration(ctx, conn, migration)
		// SQL has no way to a setting but a PRAGMA or a pragma_ function.
		// For the rest the connection stays: these run at every start, and
		// closing a database's last connection empties and removes its WAL.
		if strings.Contains(strings.ToLower(migration), "pragma") {
			conn, err = before.Renew(ctx, pool, conn)
		} else {
			err = before.Restore(ctx, conn)
		}
		if failure != nil && !isDuplicateColumn(failure) {
			return fmt.Errorf("migration %d: %w", index, failure)
		}
		if err != nil {
			return fmt.Errorf("after migration %d: %w", index, err)
		}
	}
	return nil
}

// runMigration waits up to 30 seconds for each lock it needs, not the
// app's usual 5: another start may be in the middle of a long migration.
func runMigration(
	ctx context.Context, conn *sql.Conn, migration string,
) error {
	if err := zerobyte.Refuse(migration); err != nil {
		return err
	}
	_, err := conn.ExecContext(ctx, "PRAGMA busy_timeout = 30000")
	if err == nil {
		_, err = conn.ExecContext(ctx, migration)
	}
	if walopen.Locked(err) {
		return fmt.Errorf("another process holds the database's write "+
			"lock. Wait until it is done, or stop it, and start this app "+
			"again: %w", err)
	}
	return err
}

// isDuplicateColumn matches the one class of migration error the family
// convention treats as success: an additive ALTER TABLE ... ADD COLUMN
// re-run against a database that already has it.
func isDuplicateColumn(err error) bool {
	return strings.Contains(err.Error(), "duplicate column")
}
