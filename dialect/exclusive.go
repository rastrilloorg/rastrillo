package dialect

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"time"

	"amadan.net/rastrillo/rastrillo/internal/wholetx"
)

const (
	// lockRows is how many locks there are. A name is hashed to one, so
	// the table never grows and holds nothing about anyone. Names that
	// share a row only wait for each other.
	lockRows = 256
	// tries bounds how often Exclusive runs fn when other transactions
	// keep ending it.
	tries = 4
)

// Tx is what a function given to Exclusive works with. It has no Commit,
// because Exclusive commits, and no BeginTx, because it has begun.
type Tx interface {
	ExecContext(ctx context.Context, query string,
		args ...any) (sql.Result, error)
	QueryContext(ctx context.Context, query string,
		args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
	PrepareContext(ctx context.Context, query string) (*sql.Stmt, error)
}

// Exclusive runs fn in a transaction that no other Exclusive with one of
// the same names, in any process, runs beside. What fn reads therefore
// includes everything earlier ones committed. It commits when fn returns
// nil, and otherwise rolls back and returns fn's error.
//
// A name is only compared as it is written. Where the database takes two
// texts for one, as a MySQL column does that ignores case, both must give the
// same name: make it of a number, or of the id the database has, and not of
// what a request says.
//
// fn may run again, up to four times in all, when the database ends its
// transaction because of another one. It must use only the transaction it
// is given, and must not call Exclusive. It should stop at the first error
// and return it. On MySQL and Postgres, if it drops one that ended the
// transaction, nothing is saved and Exclusive fails, but does not try again.
// SQLite too ends a transaction for a few errors, such as a full disk or a
// broken ON CONFLICT ROLLBACK, and there what fn does afterwards is saved.
//
// fn is for reading and changing rows. On MySQL a statement that changes the
// schema commits what came before it, and a table that is not InnoDB's keeps
// what fn wrote, so neither can be undone.
//
// SQLite has one writer, so there every Exclusive waits for every other
// whatever the names, as BEGIN IMMEDIATE has always done.
func Exclusive(
	ctx context.Context, database *sql.DB, names []string,
	fn func(tx Tx) error,
) error {
	on, err := Of(database)
	if err != nil {
		return err
	}
	if on == SQLite {
		// Cancelled during the COMMIT, it would be saved and reported as
		// not.
		return wholetx.Immediate(ctx, context.WithoutCancel(ctx), database,
			func(conn *sql.Conn) error { return fn(conn) })
	}
	rows := rowsFor(names)
	for try := 1; ; try++ {
		err := locked(ctx, database, on, rows, fn)
		if err == nil || !Retryable(err) || try == tries {
			return err
		}
		// Two that collided should not start again together.
		wait := time.Duration(rand.IntN(20*try)+1) * time.Millisecond
		select {
		case <-ctx.Done():
			return err
		case <-time.After(wait):
		}
	}
}

// rowsFor is the rows of names, sorted, so that two calls lock the rows
// they share in the same order.
func rowsFor(names []string) []int {
	rows := make([]int, len(names))
	for index, name := range names {
		rows[index] = int(sha256.Sum256([]byte(name))[0])
	}
	slices.Sort(rows)
	return slices.Compact(rows)
}

func locked(
	ctx context.Context, database *sql.DB, on Dialect, rows []int,
	fn func(tx Tx) error,
) error {
	conn, err := database.Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	// Under REPEATABLE READ, MySQL's usual level, fn could read a state
	// from before it had the lock.
	options := &sql.TxOptions{Isolation: sql.LevelReadCommitted}
	return wholetx.Run(ctx, conn, on == MySQL, options,
		func(tx *sql.Tx) error {
			if err := take(ctx, tx, on, rows); err != nil {
				return err
			}
			return fn(tx)
		})
}

// take locks one row a statement: MySQL may read a short list by scanning
// the table, and would then wait for rows nobody asked for.
func take(ctx context.Context, tx *sql.Tx, on Dialect, rows []int) error {
	query := on.Bind(`SELECT id FROM rastrillo_locks WHERE id = ? FOR UPDATE`)
	for _, row := range rows {
		err := tx.QueryRowContext(ctx, query, row).Scan(new(int))
		if errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("rastrillo/dialect: rastrillo_locks has no "+
				"row %d, and nothing may run unlocked; migrate.Apply "+
				"fills the table", row)
		}
		if err != nil {
			return fmt.Errorf("rastrillo/dialect: take a lock: %w", err)
		}
	}
	return nil
}

// transactional ends a CREATE TABLE whose rows a transaction must hold and
// undo. MySQL has kinds of table that cannot. Its row format, which decides
// how long a key may be, is named because a server can have another default.
func (on Dialect) transactional() string {
	if on == MySQL {
		return " ENGINE = InnoDB ROW_FORMAT = DYNAMIC"
	}
	return ""
}

// CreateLocks makes and fills the table Exclusive locks rows of, if it is
// not there. migrate.Apply calls it; an app has no need to. SQLite has
// no such table.
func CreateLocks(ctx context.Context, database Tx, on Dialect) error {
	if on == SQLite {
		return nil
	}
	_, err := database.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS
		rastrillo_locks (id INT PRIMARY KEY)`+on.transactional())
	if err != nil {
		return fmt.Errorf("rastrillo/dialect: create the locks: %w", err)
	}
	var count int
	err = database.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM rastrillo_locks`).Scan(&count)
	if err != nil || count == lockRows {
		return err
	}
	var values strings.Builder
	for row := range lockRows {
		if row > 0 {
			values.WriteString(", ")
		}
		fmt.Fprintf(&values, "(%d)", row)
	}
	insert := `INSERT INTO rastrillo_locks (id) VALUES ` + values.String()
	if on == MySQL {
		insert += ` ON DUPLICATE KEY UPDATE id = id`
	} else {
		insert += ` ON CONFLICT DO NOTHING`
	}
	if _, err := database.ExecContext(ctx, insert); err != nil {
		return fmt.Errorf("rastrillo/dialect: fill the locks: %w", err)
	}
	return nil
}
