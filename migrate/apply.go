package migrate

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"strings"
	"time"

	"amadan.net/rastrillo/rastrillo/dialect"
	"amadan.net/rastrillo/rastrillo/internal/sqlitesettings"
	"amadan.net/rastrillo/rastrillo/internal/zerobyte"
)

// WriterSource is anything that can hand Apply the app's single-writer
// pool. *db.DB satisfies it, so every existing Apply call compiles
// unchanged; an app that manages its own *sql.DB passes Pool(w).
//
// An interface rather than *db.DB because db.DB carries a *gorm.DB,
// and requiring it here is what made every package with a schema drag
// GORM into apps that do not use it.
type WriterSource interface {
	Writer() *sql.DB
}

// Pool adapts a bare *sql.DB for Apply. It must be the app's writer —
// capped at one open connection, as SQLite allows one writer — because
// Apply pins that connection for the whole run.
func Pool(w *sql.DB) WriterSource { return pool{w} }

type pool struct{ w *sql.DB }

func (p pool) Writer() *sql.DB { return p.w }

// LedgerDDL is exported so `rastrillo migration baseline` can create
// the ledger table without duplicating its shape.
const LedgerDDL = `CREATE TABLE IF NOT EXISTS rastrillo_migrations (
  id         TEXT PRIMARY KEY,
  applied_at TEXT NOT NULL,
  checksum   TEXT NOT NULL
);`

// Result reports what a call did, so an app can log one line at boot.
type Result struct {
	Applied []string
	Skipped int
	// Adopted says a database with tables but no ledger was recognised
	// and stamped. Applied is then usually empty — adoption runs no
	// DDL against a live database — except for migrations marked
	// PostAdoption, which are exactly the ones adoption exists to let
	// run.
	Adopted bool
	// Problems are declarations that disagree with the migrated
	// schema. They are for the boot log and never fail Apply.
	Problems []Problem
}

// Apply runs every migration in s that the ledger does not already
// record, in order, each in its own BEGIN IMMEDIATE transaction with
// its ledger row written inside that same transaction.
//
// Three properties follow from that shape, and all three matter for a
// hibernating app the activator may SIGKILL at any moment: a wake
// killed mid-migration rolls back cleanly and the next wake retries
// from the same point; progress is preserved across wakes, so a long
// set converges even if every wake is cut short; and when two
// instances boot at once, BEGIN IMMEDIATE serialises them onto the
// same migration — the loser blocks on the lock, and once it gets it,
// re-checks the ledger, finds the row the winner just committed, and
// skips instead of re-running the migration. If the winner ran different
// SQL for that ID, the loser refuses, as it would had it started later.
//
// An instance that finds the write lock taken waits for as long as the
// other one goes on recording migrations; see waitForLock.
//
// All this is SQLite. On MySQL and Postgres one instance migrates at a
// time and the others wait; Postgres undoes a migration that fails, and
// MySQL, which cannot, goes on from the statement that did (mysql.go).
// Neither adopts a database, since other apps may have tables in it. What
// keeps the others out is a lock of the connection's, so it must go to the
// server itself, or through a pooler that keeps one of the server's for it.
// One that shares them between transactions, as PgBouncer can, will not do:
// give Apply a pool of its own then, on the server's address.
//
// The whole run happens on one pinned connection. PRAGMA foreign_keys
// is per-connection state and SQLite's twelve-step table rebuild
// requires toggling it outside the transaction, so a pooled
// connection would be a correctness bug, not just a slow path. runOne
// takes back what a migration sets on it.
func Apply(
	ctx context.Context, d WriterSource, s *Set,
) (res Result, err error) {
	on, err := dialect.Of(d.Writer())
	if err != nil {
		return res, err
	}
	if on != dialect.SQLite {
		return applyServer(ctx, d.Writer(), on, s)
	}
	res, err = applySQLite(ctx, d.Writer(), s)
	if err == nil {
		res.Problems = declarationProblems(ctx, d.Writer(), s)
	}
	return res, err
}

func applySQLite(
	ctx context.Context, writer *sql.DB, set *Set,
) (res Result, err error) {
	conn, err := writer.Conn(ctx)
	if err != nil {
		return res, err
	}
	// Deferred, so that a Go migration that panics gives it back.
	defer conn.Close()
	if err := waitForLock(ctx, conn, LedgerDDL); err != nil {
		return res, fmt.Errorf("migrate: create ledger: %w", err)
	}

	// Before any DDL: to runOne's ledger re-check a repeated ID is one that
	// another instance applied, and it would be skipped in silence.
	migrations, err := set.AllOn(dialect.SQLite)
	if err == nil {
		err = validate(migrations)
	}
	if err != nil {
		return res, err
	}
	applied, err := readLedger(ctx, conn)
	if err != nil {
		return res, err
	}
	if len(applied) == 0 {
		stamped, err := adopt(ctx, conn, migrations)
		if err != nil {
			return res, err
		}
		if stamped == len(migrations) {
			return Result{Adopted: true, Skipped: stamped}, nil
		}
		// The rest is pending, and runs below. Read again even when nothing
		// was stamped: another instance may have filled the ledger since,
		// and its rows must be checked.
		res.Adopted = stamped > 0
		if applied, err = readLedger(ctx, conn); err != nil {
			return res, err
		}
	}
	return runPending(ctx, conn, migrations, applied, res)
}

// runPending runs the migrations the ledger has not recorded.
func runPending(
	ctx context.Context, conn *sql.Conn, migrations []Migration,
	applied map[string]string, res Result,
) (Result, error) {
	for _, migration := range migrations {
		recorded, ok := applied[migration.ID]
		if !ok {
			// Not for one that has run: the ledger holds the checksum of
			// its file, so the file has to stay as it is.
			if err := zerobyte.Refuse(migration.SQL); err != nil {
				return res, fmt.Errorf("migrate: %s: %w", migration.ID, err)
			}
			didApply, err := runOne(ctx, conn, migration)
			if err != nil {
				return res, fmt.Errorf("migrate: %s: %w", migration.ID, err)
			}
			if didApply {
				res.Applied = append(res.Applied, migration.ID)
				continue
			}
			// Another instance recorded it first, perhaps from different
			// SQL. Read what it wrote, so losing the race is refused as
			// starting second is.
			if applied, err = readLedger(ctx, conn); err != nil {
				return res, err
			}
			recorded = applied[migration.ID]
		}
		if err := refuseEdited(migration, recorded); err != nil {
			return res, err
		}
		res.Skipped++
	}
	return res, nil
}

// refuseEdited compares a migration with the checksum the ledger holds
// for it. A Go migration has no SQL to compare. A blank checksum never
// matches: nothing says which SQL ran, so it is no proof that this did.
func refuseEdited(migration Migration, recorded string) error {
	if migration.SQL == "" || recorded == Checksum(migration.SQL) {
		return nil
	}
	return edited(migration)
}

func edited(migration Migration) error {
	return fmt.Errorf(
		"migrate: %s was applied with different SQL "+
			"than the file now contains; migrations are "+
			"immutable once applied — add a new one "+
			"instead of editing this", migration.ID)
}

func readLedger(ctx context.Context, conn *sql.Conn) (map[string]string, error) {
	rows, err := conn.QueryContext(ctx, "SELECT id, checksum FROM rastrillo_migrations")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var id, sum string
		if err := rows.Scan(&id, &sum); err != nil {
			return nil, err
		}
		out[id] = sum
	}
	return out, rows.Err()
}

// needsRebuild reports whether a migration performs SQLite's
// twelve-step table rebuild, which must run with foreign keys off and
// a foreign_key_check before commit.
//
// It is a text match, so it is a heuristic — but not a lossy one for
// the shape that matters. SQLite offers no way to finish a rebuild
// except by renaming the replacement table into place, so every
// rebuild ends in "ALTER TABLE ... RENAME TO ...", gormlite's
// included. "DROP COLUMN" is here for a hand-written migration using
// SQLite's own newer syntax, which rebuilds internally.
//
// A third clause matched "__TEMP__" and could never fire: gormlite
// names the table "<table>__temp", which uppercases to "..._TEMP"
// with no trailing underscores. It was removed rather than corrected
// to "__TEMP", because RENAME TO already covers every rebuild and
// widening the match would only add false positives — and a false
// positive is not free, since it runs foreign_key_check over the
// whole database and can fail a boot on a pre-existing violation the
// migration had nothing to do with.
func needsRebuild(sql string) bool {
	u := strings.ToUpper(sql)
	return strings.Contains(u, "DROP COLUMN") ||
		strings.Contains(u, "RENAME TO")
}

// evict marks conn unusable so the pool discards it instead of
// reusing it. It is only called when a cleanup step (a ROLLBACK, or
// putting settings back) itself fails. Returning conn to the pool in
// that state would hand the app's only writer connection to whatever
// runs next with an open transaction still holding the write lock, or
// foreign keys silently off, for the rest of the process; database/sql
// never evicts a connection on its own just because a query on it failed.
func evict(conn *sql.Conn) {
	conn.Raw(func(any) error { return driver.ErrBadConn })
}

func isRecorded(
	ctx context.Context, conn *sql.Conn, id string,
) (bool, error) {
	err := conn.QueryRowContext(ctx,
		"SELECT 1 FROM rastrillo_migrations WHERE id = ?", id).
		Scan(new(int))
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return err == nil, err
}

// record writes migration's ledger row in the transaction that ran it,
// over any row the migration wrote for its own ID: that one's checksum
// would refuse the next start. An UPDATE that finds nothing and then a
// plain INSERT, not INSERT OR REPLACE, which would also replace rows in
// other tables that a trigger on the ledger writes to.
func record(
	ctx context.Context, conn *sql.Conn, migration Migration,
) error {
	at := time.Now().UTC().Format(time.RFC3339Nano)
	sum := Checksum(migration.SQL)
	updated, err := conn.ExecContext(ctx,
		"UPDATE rastrillo_migrations SET applied_at = ?, checksum = ? "+
			"WHERE id = ?", at, sum, migration.ID)
	if err != nil {
		return err
	}
	if count, err := updated.RowsAffected(); count > 0 || err != nil {
		return err
	}
	_, err = conn.ExecContext(ctx,
		"INSERT INTO rastrillo_migrations (id, applied_at, checksum) "+
			"VALUES (?, ?, ?)", migration.ID, at, sum)
	return err
}

// runOne applies one migration inside its own BEGIN IMMEDIATE
// transaction and reports whether this call was the one that applied
// it. false, nil means it was skipped because another instance
// already applied it — not an error here; runPending then checks that
// instance ran the same SQL.
func runOne(
	ctx context.Context, conn *sql.Conn, migration Migration,
) (applied bool, err error) {
	before, err := sqlitesettings.Read(ctx, conn)
	if err != nil {
		return false, err
	}
	// SQLite keeps a setting until the connection closes, and this one is
	// the app's writer until it stops. In a defer for a Go migration that
	// panics, and detached because ctx may be why the migration failed.
	defer func() {
		restoreErr := before.Restore(context.WithoutCancel(ctx), conn)
		if restoreErr != nil {
			evict(conn)
			if err == nil {
				err = restoreErr
			}
		}
	}()
	rebuild := migration.SQL != "" && needsRebuild(migration.SQL)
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
		applied = true
		return runAndRecord(ctx, conn, migration, rebuild)
	})
	return applied && err == nil, err
}

func runAndRecord(
	ctx context.Context, conn *sql.Conn, migration Migration, rebuild bool,
) (err error) {
	if migration.Fn != nil {
		// conn itself, never the app's writer pool: that pool has
		// exactly one connection (SQLite allows one writer) and this
		// run already holds it, so a Fn that asked the pool would
		// deadlock until the boot deadline.
		err = migration.Fn(ctx, conn)
	} else {
		_, err = conn.ExecContext(ctx, migration.SQL)
	}
	if err == nil && rebuild {
		err = checkForeignKeys(ctx, conn)
	}
	if err != nil {
		return err
	}
	return record(ctx, conn, migration)
}
