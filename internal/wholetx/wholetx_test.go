package wholetx_test

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"sync/atomic"
	"testing"

	"amadan.net/rastrillo/rastrillo/internal/servertest"
	"amadan.net/rastrillo/rastrillo/internal/wholetx"
)

// slow is a context that has ended before those that wait for it hear so,
// as any has for a moment.
type slow struct {
	context.Context
	ended atomic.Bool
}

func (ctx *slow) Err() error {
	if ctx.ended.Load() {
		return context.Canceled
	}
	return nil
}

func (ctx *slow) AfterFunc(func()) (stop func() bool) {
	return func() bool { return true }
}

func TestNothingIsSavedOnceTheContextHasEnded(t *testing.T) {
	database := servertest.OpenSQLite(t)
	if _, err := database.Exec(`CREATE TABLE a (id INT)`); err != nil {
		t.Fatal(err)
	}
	conn, err := database.Conn(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	live, cancel := context.WithCancel(t.Context())
	defer cancel()
	ctx := &slow{Context: live}
	err = wholetx.Run(ctx, conn, false, nil, func(tx *sql.Tx) error {
		_, err := tx.Exec(`INSERT INTO a VALUES (1)`)
		ctx.ended.Store(true)
		return err
	})
	if !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v, want that it was cancelled", err)
	}
	conn.Close()
	var rows int
	err = database.QueryRow(`SELECT COUNT(*) FROM a`).Scan(&rows)
	if err != nil || rows != 0 {
		t.Errorf("%d rows were saved, %v", rows, err)
	}
}

// Ended as its work ends, a transaction was not ended by the database.
func TestTheContextIsNotTakenForTheDatabase(t *testing.T) {
	conn, err := servertest.OpenMySQL(t).Conn(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	for _, settled := range []bool{false, true} {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		err = wholetx.Run(ctx, conn, true, nil, func(tx *sql.Tx) error {
			cancel()
			for settled { // until database/sql has heard
				_, err := tx.Exec(`DO 1`)
				settled = !errors.Is(err, sql.ErrTxDone)
			}
			return nil
		})
		if err != context.Canceled {
			t.Errorf("err = %v, want only that it was cancelled", err)
		}
	}
}

// A driver drops the connection of a statement that is cancelled, and what
// comes next on it, before the transaction is heard to have ended, says so.
func TestADroppedConnectionIsTheContextsDoing(t *testing.T) {
	conn, err := servertest.OpenSQLite(t).Conn(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	other := errors.New("another")
	dropped := fmt.Errorf("a: %w", driver.ErrBadConn)
	both := errors.Join(dropped, other)
	for _, test := range []struct {
		cancelled bool
		err, want error
	}{
		{true, dropped, context.Canceled},
		{true, errors.Join(dropped, context.Canceled), context.Canceled},
		{false, dropped, dropped},
		{true, other, other},
		{true, both, both},
	} {
		ctx, cancel := context.WithCancel(t.Context())
		err := wholetx.Run(ctx, conn, false, nil, func(*sql.Tx) error {
			if test.cancelled {
				cancel()
			}
			return test.err
		})
		cancel()
		if err != test.want {
			t.Errorf("%v: err = %v, want %v", test.err, err, test.want)
		}
	}
}
