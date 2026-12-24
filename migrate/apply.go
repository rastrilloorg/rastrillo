package migrate

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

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
// Each migration runs on one pinned connection. PRAGMA foreign_keys
// is per-connection state and SQLite's twelve-step table rebuild
// requires toggling it outside the transaction, so a pooled
// connection would be a correctness bug, not just a slow path. After
// each one the connection is replaced, so that no setting a migration
// changed is still there for the next migration or for the app.
func Apply(
	ctx context.Context, d WriterSource, s *Set,
) (res Result, err error) {
	defer func() {
		if err == nil {
			res.Problems = declarationProblems(ctx, d.Writer(), s)
		}
	}()
	writer, err := newRunner(ctx, d.Writer())
	if err != nil {
		return res, err
	}
	defer writer.close()
	conn := writer.conn
	if err := waitForLock(ctx, conn, LedgerDDL); err != nil {
		return res, fmt.Errorf("migrate: create ledger: %w", err)
	}

	// Before any DDL: a repeated ID makes the second migration
	// carrying it look, to runOne's ledger re-check, like one another
	// instance already applied — skipped in silence, on a boot that
	// reports success.
	if err := s.Validate(); err != nil {
		return res, err
	}

	migrations := s.All()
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
			res.Adopted = true
			res.Skipped = len(migrations)
			return res, nil
		}
		// Adopted through the base set, the post-adoption migrations are
		// pending and run below like any other. Read again even when
		// nothing was stamped: another instance may have filled the
		// ledger since, and its rows must be checked.
		res.Adopted = stamped > 0
		if applied, err = readLedger(ctx, conn); err != nil {
			return res, err
		}
	}

	return writer.runPending(ctx, migrations, applied, res)
}

// runPending runs the migrations the ledger has not recorded.
func (writer *runner) runPending(
	ctx context.Context, migrations []Migration,
	applied map[string]string, res Result,
) (Result, error) {
	afterRebuild := false
	for index, migration := range migrations {
		afterRebuild = afterRebuild ||
			index > 0 && isRebuild(migrations[index-1])
		recorded, ok := applied[migration.ID]
		if !ok {
			// Not for one that has run: the ledger holds the checksum of
			// its file, so the file has to stay as it is.
			if err := zerobyte.Refuse(migration.SQL); err != nil {
				return res, fmt.Errorf("migrate: %s: %w", migration.ID, err)
			}
			didApply, err := writer.run(ctx, migration, afterRebuild)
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
			if applied, err = readLedger(ctx, writer.conn); err != nil {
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
