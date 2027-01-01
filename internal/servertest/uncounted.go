package servertest

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"fmt"
	"path/filepath"
	"testing"
)

// OpenUncounted opens a new SQLite database through a driver of an app's
// own that cannot say how many rows a statement changed, as database/sql
// allows, and gives why. What it refuses is only the count: the change is
// made. seen, if there is one, is told of each statement.
func OpenUncounted(
	t testing.TB, why error, seen func(query string),
) *sql.DB {
	t.Helper()
	plain := OpenSQLite(t)
	if seen == nil {
		seen = func(string) {}
	}
	database := sql.OpenDB(uncounted{plain.Driver(),
		"file:" + filepath.Join(t.TempDir(), "uncounted.db"), why, seen})
	t.Cleanup(func() { database.Close() })
	return database
}

type uncounted struct {
	plain driver.Driver
	dsn   string
	why   error
	seen  func(query string)
}

func (from uncounted) Driver() driver.Driver { return from }

func (from uncounted) Open(dsn string) (driver.Conn, error) {
	conn, err := from.plain.Open(dsn)
	return uncountedConn{conn, from.why, from.seen}, err
}

func (from uncounted) Connect(context.Context) (driver.Conn, error) {
	return from.Open(from.dsn)
}

// uncountedConn has only the methods every driver has, so that each
// statement goes through Prepare.
type uncountedConn struct {
	driver.Conn
	why  error
	seen func(query string)
}

func (conn uncountedConn) Prepare(query string) (driver.Stmt, error) {
	conn.seen(query)
	stmt, err := conn.Conn.Prepare(query)
	return uncountedStmt{stmt, conn.why}, err
}

type uncountedStmt struct {
	driver.Stmt
	why error
}

func (stmt uncountedStmt) ExecContext(
	ctx context.Context, args []driver.NamedValue,
) (driver.Result, error) {
	result, err := stmt.Stmt.(driver.StmtExecContext).ExecContext(ctx, args)
	return uncountedResult{result, stmt.why}, err
}

type uncountedResult struct {
	driver.Result
	why error
}

func (result uncountedResult) RowsAffected() (int64, error) {
	return 0, fmt.Errorf("this driver does not count: %w", result.why)
}
