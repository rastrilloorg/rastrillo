package dialect_test

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/go-sql-driver/mysql"
	"github.com/jackc/pgx/v5/stdlib"
	"modernc.org/sqlite"

	"amadan.net/rastrillo/rastrillo/dialect"
)

func TestBindNumbersOnlyRealPlaceholders(t *testing.T) {
	cases := map[string]string{
		`SELECT ?, ?, ?`:                  `SELECT $1, $2, $3`,
		`SELECT '?', ?`:                   `SELECT '?', $1`,
		`SELECT 'it''s ?', ?`:             `SELECT 'it''s ?', $1`,
		`SELECT "a?", ?`:                  `SELECT "a?", $1`,
		"SELECT ? -- why?\n, ?":           "SELECT $1 -- why?\n, $2",
		`SELECT /* ? */ ?`:                `SELECT /* ? */ $1`,
		`SELECT 'open ?`:                  `SELECT 'open ?`,
		`SELECT 'é?', ? /* open ?`:        `SELECT 'é?', $1 /* open ?`,
		`SELECT 1 - ? FROM a WHERE b / ?`: `SELECT 1 - $1 FROM a WHERE b / $2`,
	}
	for query, want := range cases {
		if got := dialect.Postgres.Bind(query); got != want {
			t.Errorf("Postgres.Bind(%q) = %q, want %q", query, got, want)
		}
		for _, same := range []dialect.Dialect{
			dialect.SQLite, dialect.MySQL} {
			if got := same.Bind(query); got != query {
				t.Errorf("%s.Bind(%q) = %q, want it unchanged",
					same, query, got)
			}
		}
	}
}

// What is quoted is each database's own.
func TestBindKnowsPostgresQuotes(t *testing.T) {
	for query, want := range map[string]string{
		`SELECT $$?$$, ?`:                `SELECT $$?$$, $1`,
		`SELECT $a$ $$ ? $a$, ?`:         `SELECT $a$ $$ ? $a$, $1`,
		`SELECT E'\'?', ?`:               `SELECT E'\'?', $1`,
		`SELECT E'it''s\'?', ?`:          `SELECT E'it''s\'?', $1`,
		`SELECT '\', ?, '?'`:             `SELECT '\', $1, '?'`,
		`SELECT /* /* ? */ ? */ ?`:       `SELECT /* /* ? */ ? */ $1`,
		`SELECT a$b$c, ? WHERE d$b$ = ?`: `SELECT a$b$c, $1 WHERE d$b$ = $2`,
	} {
		if got := dialect.Postgres.Bind(query); got != want {
			t.Errorf("Postgres.Bind(%q) = %q, want %q", query, got, want)
		}
	}
}

func TestSQLKnowsMySQLQuotes(t *testing.T) {
	const query = `SELECT 'a\\{a}', "a\n'{a}'", ` +
		"`{a}`, {a} # {a}\n, {a}"
	want := strings.NewReplacer(" {a} ", " rastrillo_a ",
		"\n, {a}", "\n, rastrillo_a").Replace(query)
	if got := dialect.MySQL.SQL(query); got != want {
		t.Errorf("SQL = %q, want %q", got, want)
	}
}

// Where a string ends depends on sql_mode, which a Dialect does not know, so
// it must not guess what is in one.
func TestSQLRefusesWhatMySQLMayReadTwoWays(t *testing.T) {
	for _, query := range []string{
		`UPDATE {templates} SET path = '\', body = '{name}' WHERE id = ?`,
		`UPDATE {templates} SET path = '\', body = '[key]' WHERE id = ?`,
		`UPDATE {templates} SET path = "\", body = "{name}"`,
		`SELECT 'it\'s {name}'`,
	} {
		func() {
			defer func() {
				why, _ := recover().(string)
				if !strings.Contains(why, "argument") {
					t.Errorf("%s: it says %q, want a refusal", query, why)
				}
			}()
			t.Errorf("SQL = %s", dialect.MySQL.SQL(query))
		}()
		for _, on := range []dialect.Dialect{dialect.SQLite,
			dialect.Postgres} {
			on.SQL(query) // a backslash is only that there
		}
	}
}

func TestSQLNamesTheTablesAndNumbersThePlaceholders(t *testing.T) {
	const query = `SELECT '{not} ?', a FROM {sessions} JOIN {rastrillo_b}
		WHERE a = ? AND b = '{}' /* {no} */ AND {} = {a b}`
	for on, want := range map[dialect.Dialect]string{
		dialect.SQLite: `SELECT '{not} ?', a FROM sessions JOIN rastrillo_b
		WHERE a = ? AND b = '{}' /* {no} */ AND {} = {a b}`,
		dialect.MySQL: `SELECT '{not} ?', a
			FROM rastrillo_sessions JOIN rastrillo_b
		WHERE a = ? AND b = '{}' /* {no} */ AND {} = {a b}`,
		dialect.Postgres: `SELECT '{not} ?', a
			FROM rastrillo_sessions JOIN rastrillo_b
		WHERE a = $1 AND b = '{}' /* {no} */ AND {} = {a b}`,
	} {
		want = strings.ReplaceAll(want, "a\n\t\t\tFROM", "a FROM")
		if got := on.SQL(query); got != want {
			t.Errorf("%s: %s\nwant %s", on, got, want)
		}
	}
}

// key is a reserved word on MySQL, and "key" is a string there.
func TestSQLQuotesNamesInBrackets(t *testing.T) {
	const query = `SELECT [key], '[key]', a[1], [A b] FROM b WHERE [key] = ?`
	for on, want := range map[dialect.Dialect]string{
		dialect.SQLite: `SELECT "key", '[key]', a[1], [A b] FROM b ` +
			`WHERE "key" = ?`,
		dialect.MySQL: "SELECT `key`, '[key]', a[1], [A b] FROM b " +
			"WHERE `key` = ?",
		dialect.Postgres: `SELECT "key", '[key]', a[1], [A b] FROM b ` +
			`WHERE "key" = $1`,
	} {
		if got := on.SQL(query); got != want {
			t.Errorf("%s: %s\nwant %s", on, got, want)
		}
	}
}

func TestInHasOnePlaceholderPerValue(t *testing.T) {
	for count, want := range map[int]string{
		0: "(NULL)", 1: "(?)", 3: "(?, ?, ?)"} {
		if got := dialect.MySQL.In(count); got != want {
			t.Errorf("In(%d) = %q, want %q", count, got, want)
		}
	}
}

func TestTableNamesAreKeptOnSQLite(t *testing.T) {
	for _, each := range []struct {
		on         dialect.Dialect
		name, want string
	}{
		{dialect.SQLite, "sessions", "sessions"},
		{dialect.MySQL, "sessions", "rastrillo_sessions"},
		{dialect.Postgres, "sessions", "rastrillo_sessions"},
		{dialect.Postgres, "rastrillo_outbox", "rastrillo_outbox"},
	} {
		if got := each.on.Table(each.name); got != each.want {
			t.Errorf("%s.Table(%q) = %q, want %q", each.on, each.name,
				got, each.want)
		}
	}
}

func TestSQLiteIsKnown(t *testing.T) {
	database, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	on, err := dialect.Of(database)
	if err != nil || on != dialect.SQLite {
		t.Errorf("Of(sqlite) = %v, %v", on, err)
	}
	_, err = database.Exec(`CREATE TABLE a (b TEXT PRIMARY KEY)`)
	if err != nil {
		t.Fatal(err)
	}
	insert := `INSERT INTO a VALUES ('x')`
	if _, err = database.Exec(insert); err != nil {
		t.Fatal(err)
	}
	_, err = database.Exec(insert)
	if !dialect.Duplicate(fmt.Errorf("wrapped: %w", err)) {
		t.Errorf("Duplicate(%v) = false", err)
	}
}

// wrapped stands for a driver an app wraps for tracing. Such a pool has
// always worked with the packages, so it must stay SQLite.
type wrapped struct{ driver.Driver }

type marked struct {
	driver.Driver
	name string
}

func (driver marked) RastrilloDialect() string { return driver.name }

func TestOfReadsTheDriver(t *testing.T) {
	for _, each := range []struct {
		driver driver.Driver
		want   dialect.Dialect
		fails  bool
	}{
		{driver: wrapped{}, want: dialect.SQLite},
		{driver: marked{name: "mysql"}, want: dialect.MySQL},
		{driver: marked{name: "postgres"}, want: dialect.Postgres},
		{driver: marked{name: "oracle"}, fails: true},
	} {
		database := sql.OpenDB(fake{each.driver})
		defer database.Close()
		got, err := dialect.Of(database)
		if (err != nil) != each.fails || got != each.want {
			t.Errorf("Of(%T %+v) = %v, %v", each.driver, each.driver,
				got, err)
		}
	}
	if _, err := dialect.Of(nil); err == nil {
		t.Error("Of(nil) gave no error")
	}
}

// traced has what it wraps where only reflection finds it, as the usual
// tracing packages do.
type traced struct {
	inner driver.Driver
	self  *traced
}

func (*traced) Open(string) (driver.Conn, error) {
	return nil, driver.ErrBadConn
}

// viaConnector knows the connector only.
type viaConnector struct {
	wrapped
	from driver.Connector
}

// A server's pool taken for SQLite's would be used without locks.
func TestOfRefusesAWrappedServer(t *testing.T) {
	connector, err := mysql.NewConnector(mysql.NewConfig())
	if err != nil {
		t.Fatal(err)
	}
	looped := &traced{inner: &sqlite.Driver{}}
	looped.self = looped
	for name, test := range map[string]struct {
		driver driver.Driver
		opener string
	}{
		"MySQL":     {&mysql.MySQLDriver{}, "db/mysqlpool"},
		"a wrapper": {wrapped{&mysql.MySQLDriver{}}, "db/mysqlpool"},
		"a hidden one": {&traced{inner: &stdlib.Driver{}},
			"db/postgrespool"},
		"one in another": {&traced{inner: wrapped{&stdlib.Driver{}}},
			"db/postgrespool"},
		"a connector": {viaConnector{from: connector}, "db/mysqlpool"},
		"our own": {wrapped{marked{&mysql.MySQLDriver{}, "mysql"}},
			"db/mysqlpool"},
		"SQLite":         {&sqlite.Driver{}, ""},
		"SQLite wrapped": {wrapped{&sqlite.Driver{}}, ""},
		"SQLite hidden":  {looped, ""},
		"nothing":        {(*traced)(nil), ""},
	} {
		database := sql.OpenDB(fake{test.driver})
		defer database.Close()
		on, err := dialect.Of(database)
		if test.opener == "" {
			if on != dialect.SQLite || err != nil {
				t.Errorf("%s: Of = %v, %v, want SQLite", name, on, err)
			}
			continue
		}
		if err == nil || !strings.Contains(err.Error(), test.opener) {
			t.Errorf("%s: Of = %v, %v, want to hear of %s", name, on, err,
				test.opener)
		}
	}
}

// fake is a connector that only knows its driver; nothing connects.
type fake struct{ named driver.Driver }

func (from fake) Driver() driver.Driver { return from.named }

func (fake) Connect(context.Context) (driver.Conn, error) {
	return nil, driver.ErrBadConn
}

type state string

func (code state) Error() string    { return string(code) }
func (code state) SQLState() string { return string(code) }

func TestPostgresErrorsAreRead(t *testing.T) {
	joined := errors.Join(errors.New("first"), state("23505"))
	if !dialect.Duplicate(joined) || dialect.Retryable(joined) {
		t.Error("23505 is a duplicate and not worth retrying")
	}
	for _, code := range []state{"40001", "40P01"} {
		if !dialect.Retryable(fmt.Errorf("x: %w", code)) {
			t.Errorf("%s should be retried", string(code))
		}
	}
	if dialect.Duplicate(nil) || dialect.Retryable(errors.New("x")) {
		t.Error("an unrelated error was recognised")
	}
}
