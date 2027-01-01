package servertest

import (
	"context"
	"database/sql"
	"testing"
	"time"

	"amadan.net/rastrillo/rastrillo/dialect"
)

// Deadlock makes the tables deadlock_rows and deadlock_notes, the second
// for the test's own use. What it returns has the server end tx for a
// deadlock with another transaction, and gives back tx's error. It does
// so once, and later calls do nothing.
func Deadlock(
	t *testing.T, database *sql.DB,
) func(ctx context.Context, tx dialect.Tx) error {
	t.Helper()
	exec := func(query string) {
		if _, err := database.Exec(query); err != nil {
			t.Errorf("%s: %v", query, err)
		}
	}
	exec(`CREATE TABLE deadlock_rows (id INT PRIMARY KEY, n INT)`)
	exec(`CREATE TABLE deadlock_notes (id INT)`)
	exec(`INSERT INTO deadlock_rows VALUES (1, 0), (2, 0), (3, 0), (4, 0),
		(5, 0), (6, 0), (7, 0), (8, 0)`)
	done := false
	return func(ctx context.Context, tx dialect.Tx) error {
		if done {
			return nil
		}
		done = true
		return collide(ctx, t, database, tx)
	}
}

func collide(
	ctx context.Context, t *testing.T, database *sql.DB, tx dialect.Tx,
) error {
	other, err := database.Begin()
	if err != nil {
		t.Error(err)
		return err
	}
	defer other.Rollback()
	if Server() == dialect.Postgres {
		// The first to look for a deadlock is the one that ends.
		_, err = other.Exec(`SET LOCAL deadlock_timeout = '1min'`)
	}
	// MySQL ends the one that has changed fewer rows.
	_, more := other.Exec(`UPDATE deadlock_rows SET n = n + 1 WHERE id > 1`)
	const change = `UPDATE deadlock_rows SET n = 5 WHERE id = `
	_, first := tx.ExecContext(ctx, change+`1`)
	if err != nil || more != nil || first != nil {
		t.Error(err, more, first)
	}
	waited := make(chan error, 1)
	go func() {
		_, err := other.Exec(change + `1`)
		waited <- err
	}()
	time.Sleep(200 * time.Millisecond)
	_, err = tx.ExecContext(ctx, change+`2`)
	if !dialect.Retryable(err) {
		t.Errorf("err = %v, want a deadlock", err)
	}
	if err := <-waited; err != nil {
		t.Errorf("the other transaction ended: %v", err)
	}
	return err
}
