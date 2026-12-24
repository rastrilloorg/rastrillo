package migrate

import (
	"context"
	"database/sql"

	"amadan.net/rastrillo/rastrillo/internal/sqlitesettings"
)

// runner is the app's one writer connection for the length of an Apply,
// and the pool to get the next one from.
type runner struct {
	pool *sql.DB
	conn *sql.Conn
}

func newRunner(ctx context.Context, pool *sql.DB) (*runner, error) {
	conn, err := pool.Conn(ctx)
	return &runner{pool: pool, conn: conn}, err
}

func (writer *runner) close() { _ = writer.conn.Close() }

// run applies one migration as runOne does, and then goes on with a new
// connection: a "PRAGMA ignore_check_constraints" in a migration, even in
// one that failed, would otherwise hold for the next migration and for all
// that the app writes until it stops.
func (writer *runner) run(
	ctx context.Context, migration Migration, afterRebuild bool,
) (applied bool, err error) {
	before, err := sqlitesettings.Read(ctx, writer.conn)
	if err != nil {
		return false, err
	}
	applied, err = runOne(ctx, writer.conn, migration, afterRebuild)
	conn, renewErr := before.Renew(ctx, writer.pool, writer.conn)
	writer.conn = conn
	if err != nil {
		return false, err
	}
	return applied, renewErr
}

// runOne applies one migration inside its own BEGIN IMMEDIATE
// transaction and reports whether this call was the one that applied
// it. false, nil means it was skipped because another instance
// already applied it — not an error here; runPending then checks that
// instance ran the same SQL.
//
// It leaves foreign keys off after a table rebuild; run renews the
// connection.
func runOne(
	ctx context.Context, conn *sql.Conn, migration Migration,
	afterRebuild bool,
) (applied bool, err error) {
	rebuild := isRebuild(migration)
	if rebuild {
		// Per-connection, and it must be outside the transaction:
		// SQLite silently ignores this pragma inside one.
		_, err := conn.ExecContext(ctx, "PRAGMA foreign_keys=OFF")
		if err != nil {
			return false, err
		}
	}
	if err := waitForLock(ctx, conn, "BEGIN IMMEDIATE"); err != nil {
		return false, err
	}
	err = finish(ctx, conn, func() error {
		// readLedger ran before any transaction, so a racing instance
		// that applied this one and committed is invisible until now.
		// Finding it means we lost the race, not that anything failed.
		raced, err := isRecorded(ctx, conn, migration.ID)
		if raced || err != nil {
			return err
		}
		check := checkForeignKeys
		if !rebuild {
			check, err = laterCheck(ctx, conn, afterRebuild)
			if err != nil {
				return err
			}
		}
		if err := execute(ctx, conn, migration); err != nil {
			return err
		}
		if err := check(ctx, conn); err != nil {
			return err
		}
		applied = true
		return record(ctx, conn, migration)
	})
	return applied && err == nil, err
}

func execute(
	ctx context.Context, conn *sql.Conn, migration Migration,
) error {
	if migration.Fn != nil {
		// conn itself, never the app's writer pool: that pool has
		// exactly one connection (SQLite allows one writer) and this
		// run already holds it, so a Fn that asked the pool would
		// deadlock until the boot deadline.
		return migration.Fn(ctx, conn)
	}
	_, err := conn.ExecContext(ctx, migration.SQL)
	return err
}

func isRebuild(migration Migration) bool {
	return migration.SQL != "" && needsRebuild(migration.SQL)
}

// evict marks conn unusable so the pool discards it instead of
// reusing it. It is for a ROLLBACK that itself fails: back in the pool,
// that connection would be the app's only writer with an open transaction
// still holding the write lock, for the rest of the process; database/sql
// never evicts a connection on its own just because a query on it failed.
func evict(conn *sql.Conn) { sqlitesettings.Drop(conn) }
