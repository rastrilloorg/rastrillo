package dialect_test

import (
	"context"
	"errors"
	"testing"

	"amadan.net/rastrillo/rastrillo/dialect"
	"amadan.net/rastrillo/rastrillo/internal/servertest"
)

// An error would have the caller do again what is saved.
func TestWhatIsSavedIsNotReportedAsCancelled(t *testing.T) {
	var end context.CancelFunc
	database := servertest.OpenLate(t, "COMMIT", &end)
	if _, err := database.Exec(`CREATE TABLE a (id INT)`); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	end = cancel
	add := func(tx dialect.Tx) error {
		_, err := tx.ExecContext(t.Context(), `INSERT INTO a VALUES (1)`)
		return err
	}
	if err := dialect.Exclusive(ctx, database, nil, add); err != nil {
		t.Errorf("err = %v, though it was saved", err)
	}
	ended, end2 := context.WithCancel(t.Context())
	err := dialect.Exclusive(ended, database, nil, func(tx dialect.Tx) error {
		defer end2()
		return add(tx)
	})
	if !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled before the end: err = %v", err)
	}
	var rows int
	err = database.QueryRow(`SELECT COUNT(*) FROM a`).Scan(&rows)
	if err != nil || rows != 1 {
		t.Errorf("%d rows, %v, want the first one's", rows, err)
	}
}

func TestACancelledBeginLeavesNoTransaction(t *testing.T) {
	var end context.CancelFunc
	database := servertest.OpenLate(t, "BEGIN", &end)
	nothing := func(dialect.Tx) error { return nil }
	ctx, cancel := context.WithCancel(t.Context())
	end = cancel
	err := dialect.Exclusive(ctx, database, nil, nothing)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want the cancellation", err)
	}
	if err := dialect.Exclusive(
		t.Context(), database, nil, nothing); err != nil {
		t.Errorf("the next one: %v", err)
	}
}
