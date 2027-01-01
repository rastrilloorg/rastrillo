package gormrows

import (
	"context"
	"database/sql"
	"errors"
	"testing"

	"gorm.io/gorm"

	"amadan.net/rastrillo/rastrillo/dialect"
)

// busy is a transaction whose server does not get what is sent.
type busy struct {
	gorm.ConnPool
	ended bool
	why   error
}

func (*busy) ExecContext(
	context.Context, string, ...any,
) (sql.Result, error) {
	return nil, errors.New("the connection is busy")
}

func (*busy) Commit() error { return nil }
func (tx *busy) Rollback() error {
	tx.ended = true
	return nil
}

type busyToFail struct{ *busy }

func (tx busyToFail) Fail(why error) { tx.why = why }

func TestATransactionFailsWhateverTheServerHears(t *testing.T) {
	boom := errors.New("boom")
	for _, on := range []dialect.Dialect{dialect.MySQL, dialect.Postgres} {
		made := &maker{on: on}
		ends, fails := &busy{}, &busy{}
		made.fail(t.Context(), ends, boom)
		made.fail(t.Context(), busyToFail{fails}, boom)
		if !ends.ended || fails.ended || !errors.Is(fails.why, boom) {
			t.Errorf("%s: ended = %t and %t, failed for %v", on, ends.ended,
				fails.ended, fails.why)
		}
	}
}
