package dialect_test

import (
	"context"
	"database/sql"
	"errors"
	"testing"
	"time"

	"amadan.net/rastrillo/rastrillo/db/mysqlpool"
	"amadan.net/rastrillo/rastrillo/db/postgrespool"
	"amadan.net/rastrillo/rastrillo/dialect"
	"amadan.net/rastrillo/rastrillo/internal/servertest"
)

func wired(t *testing.T) (*sql.DB, *servertest.Wire) {
	t.Helper()
	dsn, ok := servertest.Address(t)
	if !ok {
		t.Skip("SQLite is not at the end of a wire")
	}
	dsn, wire := servertest.Through(t, dsn)
	open := postgrespool.Open
	if servertest.Server() == dialect.MySQL {
		open = mysqlpool.Open
	}
	database, err := open(t.Context(), dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { database.Close() })
	ready(t, database)
	return database, wire
}

// A row can come and the end of the answer not, and MySQL's driver would
// wait for that without a thought for the caller's context.
func TestARowWithoutTheEndOfItsAnswer(t *testing.T) {
	database, wire := wired(t)
	servertest.Patience(t, 300*time.Millisecond)
	answer := make(chan struct{})
	defer close(answer)
	hold := func(what string) {
		wire.HoldLast(what, 4, func() { <-answer })
	}
	arg := "?"
	if servertest.Server() == dialect.Postgres {
		arg = "$1"
	}
	for name, work := range map[string]func(ctx context.Context) error{
		"text": func(ctx context.Context) error {
			hold(`rastrillo_locks`)
			return database.QueryRowContext(ctx,
				`SELECT id FROM rastrillo_locks LIMIT 1`).Scan(new(int))
		},
		"prepared": func(ctx context.Context) error {
			stmt, err := database.PrepareContext(ctx,
				`SELECT id FROM rastrillo_locks WHERE id = `+arg)
			if err != nil {
				t.Error(err)
				return err
			}
			hold(servertest.Executes())
			return stmt.QueryRowContext(ctx, 1).Scan(new(int))
		},
		"Exclusive": func(ctx context.Context) error {
			hold(servertest.Executes())
			return dialect.Exclusive(ctx, database, []string{"x"},
				func(dialect.Tx) error { return nil })
		},
	} {
		ctx, cancel := context.WithTimeout(t.Context(),
			300*time.Millisecond)
		defer cancel()
		done := make(chan error, 1)
		go func() { done <- work(ctx) }()
		select {
		case err := <-done:
			if err == nil {
				t.Errorf("%s: no error", name)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("%s: it is still waiting for the server", name)
		}
	}
	if wire.Held() != 3 {
		t.Errorf("%d answers were held", wire.Held())
	}
	if err := database.PingContext(t.Context()); err != nil {
		t.Error(err)
	}
}

// A server that has gone silent keeps nobody longer than the caller's own
// deadline and a little, whether the work is to be saved or undone.
func TestExclusiveEndsWhenTheServerIsSilent(t *testing.T) {
	database, wire := wired(t)
	servertest.Patience(t, 300*time.Millisecond)
	answer := make(chan struct{})
	defer close(answer)
	for word, outcome := range map[string]error{
		"commit": nil, "rollback": errors.New("undo it")} {
		ctx, cancel := context.WithCancel(t.Context())
		held, done := wire.Held(), make(chan error, 1)
		go func() {
			done <- dialect.Exclusive(ctx, database, []string{"x"},
				func(dialect.Tx) error {
					wire.Hold(word+`\x00?$`, func() {
						cancel()
						<-answer
					})
					return outcome
				})
		}()
		select {
		case err := <-done:
			if err == nil || wire.Held() != held+1 {
				t.Errorf("%s: err = %v, and %d answers were held", word,
					err, wire.Held()-held)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("%s: it is still waiting for the server", word)
		}
	}
	err := dialect.Exclusive(t.Context(), database, []string{"x"},
		func(dialect.Tx) error { return nil })
	if err != nil {
		t.Errorf("the next one: %v", err)
	}
}
