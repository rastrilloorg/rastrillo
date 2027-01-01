package servertest

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"path/filepath"
	"strings"
	"testing"
)

// late is SQLite, except that a statement reports it was cancelled once it
// has run, as a real one can when the two happen together.
type late struct {
	inner driver.Driver
	at    string
	word  string // what the statement begins with
	end   *context.CancelFunc
}

// OpenLate opens a new SQLite database that calls *end once a statement
// that begins with word has run, and then says it was cancelled if that
// ended its context. It does so once each time *end is set.
func OpenLate(
	t testing.TB, word string, end *context.CancelFunc,
) *sql.DB {
	t.Helper()
	database := sql.OpenDB(late{inner: OpenSQLite(t).Driver(),
		at: filepath.Join(t.TempDir(), "late.db"), word: word, end: end})
	database.SetMaxOpenConns(1)
	t.Cleanup(func() { database.Close() })
	return database
}

func (from late) Connect(context.Context) (driver.Conn, error) {
	conn, err := from.inner.Open(from.at)
	return lateConn{conn, from.word, from.end}, err
}

func (from late) Driver() driver.Driver { return from.inner }

type lateConn struct {
	driver.Conn
	word string
	end  *context.CancelFunc
}

func (conn lateConn) ExecContext(
	ctx context.Context, query string, args []driver.NamedValue,
) (driver.Result, error) {
	result, err := conn.Conn.(driver.ExecerContext).
		ExecContext(ctx, query, args)
	if err == nil && *conn.end != nil && strings.HasPrefix(query, conn.word) {
		(*conn.end)()
		*conn.end = nil
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
	}
	return result, err
}
