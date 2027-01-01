package servertest

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"testing"

	_ "modernc.org/sqlite"

	"amadan.net/rastrillo/rastrillo/db/mysqlpool"
	"amadan.net/rastrillo/rastrillo/db/postgrespool"
	"amadan.net/rastrillo/rastrillo/dialect"
)

// Each runs test on an empty SQLite database and on one of each server
// there is. A database role runs only the servers' part: the rest of the
// suite has run the SQLite one.
func Each(t *testing.T, test func(t *testing.T, database *sql.DB)) {
	t.Helper()
	mysql, postgres := os.Getenv(mysqlServer), os.Getenv(postgresServer)
	if mysql == "" && postgres == "" {
		t.Run("sqlite", func(t *testing.T) { test(t, OpenSQLite(t)) })
	}
	if mysql != "" {
		t.Run("mysql", func(t *testing.T) { test(t, OpenMySQL(t)) })
	}
	if postgres != "" {
		t.Run("postgres", func(t *testing.T) { test(t, OpenPostgres(t)) })
	}
}

// Open is an empty database on the server there is, or a SQLite one when
// there is none. A package whose tests all open their database here has
// each of them run on every server by the database roles.
func Open(t testing.TB) *sql.DB {
	t.Helper()
	switch Server() {
	case dialect.MySQL:
		return OpenMySQL(t)
	case dialect.Postgres:
		return OpenPostgres(t)
	}
	return OpenSQLite(t)
}

// SQL is a test's own statement for database, written as dialect.SQL
// takes it.
func SQL(t testing.TB, database *sql.DB, query string) string {
	t.Helper()
	on, err := dialect.Of(database)
	if err != nil {
		t.Fatal(err)
	}
	return on.SQL(query)
}

// OpenSQLite opens a new, empty database in a file of its own.
func OpenSQLite(t testing.TB) *sql.DB {
	t.Helper()
	database, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "test.db")+
		"?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)"+
		"&_pragma=foreign_keys(1)")
	if err != nil {
		t.Fatal(err)
	}
	database.SetMaxOpenConns(1)
	t.Cleanup(func() { database.Close() })
	return database
}

// OpenMySQL opens a new, empty database, dropped when the test ends.
func OpenMySQL(t testing.TB) *sql.DB {
	t.Helper()
	database, err := mysqlpool.Open(context.Background(), MySQL(t))
	return opened(t, database, err)
}

// OpenPostgres is OpenMySQL for Postgres.
func OpenPostgres(t testing.TB) *sql.DB {
	t.Helper()
	database, err := postgrespool.Open(context.Background(), Postgres(t))
	return opened(t, database, err)
}

func opened(t testing.TB, database *sql.DB, err error) *sql.DB {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { database.Close() })
	return database
}

// Server is the kind of server there is, or SQLite when there is none.
func Server() dialect.Dialect {
	switch {
	case os.Getenv(mysqlServer) != "":
		return dialect.MySQL
	case os.Getenv(postgresServer) != "":
		return dialect.Postgres
	}
	return dialect.SQLite
}

// Address is the DSN of a new, empty database on the server there is. ok
// is false when there is none, and a test then makes a SQLite file.
func Address(t testing.TB) (dsn string, ok bool) {
	t.Helper()
	switch Server() {
	case dialect.MySQL:
		return MySQL(t), true
	case dialect.Postgres:
		return Postgres(t), true
	}
	return "", false
}
