package mysqlpool_test

import (
	"context"
	"database/sql"
	"errors"
	"testing"

	"amadan.net/rastrillo/rastrillo/dialect"
	"amadan.net/rastrillo/rastrillo/internal/servertest"
)

// afterwards are what an app may do that has not heard, or has dropped the
// error.
var afterwards = map[string]func(tx *sql.Tx, before *sql.Stmt) error{
	"a statement": func(tx *sql.Tx, _ *sql.Stmt) error {
		_, err := tx.Exec(`INSERT INTO deadlock_notes VALUES (2)`)
		return err
	},
	"a query": func(tx *sql.Tx, _ *sql.Stmt) error {
		return tx.QueryRow(`SELECT id FROM deadlock_rows`).Scan(new(int))
	},
	"one prepared before": func(_ *sql.Tx, before *sql.Stmt) error {
		_, err := before.Exec(2)
		return err
	},
	"one prepared after": func(tx *sql.Tx, _ *sql.Stmt) error {
		_, err := tx.Prepare(`INSERT INTO deadlock_notes VALUES (?)`)
		return err
	},
	"nothing": func(*sql.Tx, *sql.Stmt) error { return errors.New("none") },
}

// MySQL itself would save each later statement on its own.
func TestATransactionThatTheServerEndedStaysEnded(t *testing.T) {
	for name, after := range afterwards {
		t.Run(name, func(t *testing.T) {
			database := servertest.OpenMySQL(t)
			database.SetMaxOpenConns(2)
			collide := servertest.Deadlock(t, database)
			for _, commit := range []bool{true, false} {
				err := endedBy(t, database, commit, after,
					func(ctx context.Context, tx *sql.Tx) {
						collide(ctx, tx)
					})
				if (err != nil) != commit {
					t.Errorf("commit %t: err = %v", commit, err)
				}
				// There is one deadlock. For the rollback the server only
				// says that there was another, and the transaction is still
				// there for it to undo.
				collide = func(_ context.Context, tx dialect.Tx) error {
					_, err := tx.ExecContext(t.Context(), `SIGNAL SQLSTATE
						'40001' SET MYSQL_ERRNO = 1213`)
					return err
				}
			}
		})
	}
}

// endedBy has the server end a transaction, which goes on, and is then
// committed or rolled back. The error is that one's.
func endedBy(
	t *testing.T, database *sql.DB, commit bool,
	after func(*sql.Tx, *sql.Stmt) error,
	end func(context.Context, *sql.Tx),
) error {
	t.Helper()
	tx, err := database.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	before, err := tx.Prepare(`INSERT INTO deadlock_notes VALUES (?)`)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := before.Exec(1); err != nil {
		t.Fatal(err)
	}
	end(t.Context(), tx)
	if err := after(tx, before); err == nil {
		t.Error("the transaction goes on")
	}
	finish := tx.Rollback
	if commit {
		finish = tx.Commit
	}
	err = finish()
	var notes int
	again := database.QueryRow(`SELECT COUNT(*) FROM deadlock_notes`).
		Scan(&notes)
	if again != nil || notes != 0 {
		t.Errorf("%d notes are saved, %v", notes, again)
	}
	_, again = database.Exec(`DELETE FROM deadlock_notes WHERE id = 3`)
	if again != nil {
		t.Errorf("the connection is no use: %v", again)
	}
	return err
}

// As the server is set, waiting too long for a lock ends the transaction or
// only the statement.
func TestALockTimeoutEndsWhatTheServerSays(t *testing.T) {
	database := servertest.OpenMySQL(t)
	for _, query := range []string{`CREATE TABLE held (id INT PRIMARY KEY)`,
		`INSERT INTO held VALUES (1), (2)`} {
		if _, err := database.Exec(query); err != nil {
			t.Fatal(err)
		}
	}
	var ends bool
	err := database.QueryRow(`SELECT @@innodb_rollback_on_timeout`).
		Scan(&ends)
	holder, begun := database.Begin()
	tx, also := database.Begin()
	if err := errors.Join(err, begun, also); err != nil {
		t.Fatal(err)
	}
	defer holder.Rollback()
	defer tx.Rollback()
	_, err = holder.Exec(`DELETE FROM held WHERE id = 1`)
	_, set := tx.Exec(`SET SESSION innodb_lock_wait_timeout = 1`)
	if err := errors.Join(err, set); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(`DELETE FROM held WHERE id = 1`); err == nil {
		t.Fatal("it did not wait")
	}
	_, err = tx.Exec(`DELETE FROM held WHERE id = 2`)
	if commit := tx.Commit(); (err != nil) != ends ||
		(commit != nil) != ends {
		t.Errorf("err = %v, then %v, though the server ends it: %t", err,
			commit, ends)
	}
}
