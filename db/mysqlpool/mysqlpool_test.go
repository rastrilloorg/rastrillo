package mysqlpool_test

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/go-sql-driver/mysql"

	"amadan.net/rastrillo/rastrillo/db/mysqlpool"
	"amadan.net/rastrillo/rastrillo/dialect"
	"amadan.net/rastrillo/rastrillo/internal/servertest"
)

func TestOnlyNewEnoughMySQLIsSupported(t *testing.T) {
	for version, want := range map[string]bool{
		"8.0.17": true, "8.0.45": true, "8.4.6": true, "9.1.0": true,
		"8.0.28-0ubuntu0.20.04.3": true,
		"8.0.16":                  false, "5.7.44-log": false,
		"10.11.6-MariaDB-1": false, "": false, "eight": false,
	} {
		if err := mysqlpool.Supported(version, 16384); (err == nil) != want {
			t.Errorf("supported(%q) = %v", version, err)
		}
	}
	if mysqlpool.Supported("8.4.6", 8192) == nil {
		t.Error("pages too small for the indexes are let through")
	}
}

func open(t *testing.T, dsn string) *sql.DB {
	t.Helper()
	database, err := mysqlpool.Open(context.Background(), dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { database.Close() })
	return database
}

func TestAConnectionHasTheSettingsPackagesRelyOn(t *testing.T) {
	// What an app might ask for must not undo any of them.
	dsn := servertest.MySQL(t) + "?loc=Europe%2FDublin&parseTime=false" +
		"&sql_mode=%27NO_ZERO_DATE%27&time_zone=%27%2B05%3A00%27"
	database := open(t, dsn)
	if on, err := dialect.Of(database); err != nil || on != dialect.MySQL {
		t.Errorf("Of = %v, %v", on, err)
	}
	var mode, zone string
	err := database.QueryRow(`SELECT @@sql_mode, @@time_zone`).
		Scan(&mode, &zone)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(mode, "STRICT_TRANS_TABLES") ||
		!strings.Contains(mode, "NO_ZERO_DATE") || zone != "+00:00" {
		t.Errorf("sql_mode %q, time_zone %q", mode, zone)
	}
	_, err = database.Exec(`CREATE TABLE words (word VARCHAR(4), at
		DATETIME(6))`)
	if err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 7, 1, 12, 0, 0, 123456000, time.UTC)
	_, err = database.Exec(`INSERT INTO words VALUES (?, ?)`, "é🌾", at)
	if err != nil {
		t.Fatal(err)
	}
	var word string
	var read time.Time
	err = database.QueryRow(`SELECT word, at FROM words`).Scan(&word, &read)
	if err != nil || word != "é🌾" || !read.Equal(at) ||
		read.Location() != time.UTC {
		t.Errorf("read %q, %v, %v", word, read, err)
	}
	_, err = database.Exec(`UPDATE words SET word = 'far too long'`)
	if err == nil {
		t.Error("a value too long for its column was cut to fit")
	}
	// Rows matched, not rows changed: packages read 0 as "not there".
	result, err := database.Exec(`UPDATE words SET word = ?`, "é🌾")
	if err != nil {
		t.Fatal(err)
	}
	if count, _ := result.RowsAffected(); count != 1 {
		t.Errorf("an update that changed nothing matched %d rows", count)
	}
}

func TestAPoolOpenedElsewhereIsRefused(t *testing.T) {
	database, err := sql.Open("mysql", servertest.MySQL(t))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	_, err = dialect.Of(database)
	if err == nil || !strings.Contains(err.Error(), "db/mysqlpool") {
		t.Errorf("Of = %v, want an error naming db/mysqlpool", err)
	}
}

func TestADuplicateIsRecognised(t *testing.T) {
	database := open(t, servertest.MySQL(t))
	for _, statement := range []string{
		`CREATE TABLE once (id INT PRIMARY KEY)`,
		`INSERT INTO once VALUES (1)`} {
		if _, err := database.Exec(statement); err != nil {
			t.Fatal(err)
		}
	}
	_, err := database.Exec(`INSERT INTO once VALUES (1)`)
	if !dialect.Duplicate(err) || dialect.Retryable(err) {
		t.Errorf("Duplicate(%v) = false", err)
	}
}

func TestOpenReportsAServerThatIsNotThere(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, err := mysqlpool.Open(ctx, "root:hunter2@tcp(127.0.0.1:1)/app")
	if err == nil {
		t.Fatal("no error")
	}
	if strings.Contains(err.Error(), "hunter2") {
		t.Errorf("the error shows the password: %v", err)
	}
	if _, err = mysqlpool.Open(ctx, "root@tcp(127.0.0.1:1)/"); err == nil ||
		!strings.Contains(err.Error(), "name") {
		t.Errorf("a DSN with no database name gave %v", err)
	}
}

func TestOpenConfigLeavesTheConfigAlone(t *testing.T) {
	config, err := mysql.ParseDSN(servertest.MySQL(t))
	if err != nil {
		t.Fatal(err)
	}
	before := config.FormatDSN()
	database, err := mysqlpool.OpenConfig(context.Background(), config)
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	if after := config.FormatDSN(); after != before {
		t.Errorf("config changed from %s to %s", before, after)
	}
}

// Any of these would leave a change unsaved, or unable to be undone.
func TestSettingsThatBreakTransactionsAreOverridden(t *testing.T) {
	config, err := mysql.ParseDSN(servertest.MySQL(t))
	if err != nil {
		t.Fatal(err)
	}
	config.Params = map[string]string{"autocommit": "0",
		"@@session.autocommit": "0", "completion_type": "'CHAIN'",
		"DEFAULT_STORAGE_ENGINE": "'MyISAM'"}
	database, err := mysqlpool.OpenConfig(context.Background(), config)
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	var got string
	err = database.QueryRow(`SELECT CONCAT_WS(' ', @@autocommit,
		@@completion_type, @@default_storage_engine)`).Scan(&got)
	if want := "1 NO_CHAIN InnoDB"; err != nil || got != want {
		t.Errorf("settings = %q, %v, want %q", got, err, want)
	}
}

// A hook of the app's runs just before each connection, after the DSN.
func TestNothingAnAppSetsUndoesTheSettings(t *testing.T) {
	config, err := mysql.ParseDSN(servertest.MySQL(t))
	if err != nil {
		t.Fatal(err)
	}
	err = config.Apply(mysql.BeforeConnect(
		func(_ context.Context, now *mysql.Config) error {
			now.Params = map[string]string{"autocommit": "0",
				"character_set_results": "latin1", "sql_select_limit": "1",
				"transaction_isolation": "'READ-UNCOMMITTED'",
				"collation_connection":  "latin1_swedish_ci",
				"time_zone":             "'+05:00'", "sql_mode": "'ANSI'",
				"default_storage_engine": "'MyISAM'"}
			return nil
		}))
	if err != nil {
		t.Fatal(err)
	}
	database, err := mysqlpool.OpenConfig(t.Context(), config)
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	writes, err := database.Conn(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer writes.Close()
	reads, err := database.Conn(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer reads.Close()
	for _, query := range []string{`CREATE TABLE words (word TEXT)`,
		`INSERT INTO words VALUES ('é'), ('b')`} {
		if _, err := writes.ExecContext(t.Context(), query); err != nil {
			t.Fatal(err)
		}
	}
	rows, err := reads.QueryContext(t.Context(), `SELECT word FROM words
		ORDER BY word DESC`)
	if err != nil {
		t.Fatal(err)
	}
	var words []string
	for rows.Next() {
		var word string
		if err := rows.Scan(&word); err != nil {
			t.Fatal(err)
		}
		words = append(words, word)
	}
	if got := strings.Join(words, " "); got != "é b" || rows.Err() != nil {
		t.Errorf("another connection reads %q, %v", got, rows.Err())
	}
	var got string
	err = reads.QueryRowContext(t.Context(), `SELECT CONCAT_WS(' ',
		@@time_zone, @@transaction_isolation, @@default_storage_engine,
		@@collation_connection, @@sql_mode)`).Scan(&got)
	want := "+00:00 READ-COMMITTED InnoDB utf8mb4_0900_bin "
	if err != nil || !strings.HasPrefix(got, want) ||
		!strings.Contains(got, "ANSI") ||
		!strings.Contains(got, "STRICT_TRANS_TABLES") {
		t.Errorf("settings = %q, %v, want %q and both modes", got, err, want)
	}
}

func TestTheAppsIsolationIsKept(t *testing.T) {
	database := open(t, servertest.MySQL(t)+
		"?transaction_isolation=%27SERIALIZABLE%27")
	var level string
	err := database.QueryRow(`SELECT @@transaction_isolation`).Scan(&level)
	if err != nil || level != "SERIALIZABLE" {
		t.Errorf("isolation = %q, %v", level, err)
	}
}

// Closing rows early must leave the connection at the start of the next
// answer, and hide nothing that the driver can say about them.
func TestRowsClosedEarlyLeaveTheConnectionUsable(t *testing.T) {
	servertest.MySQL(t)
	dsn, _ := servertest.Address(t)
	config, err := mysql.ParseDSN(dsn)
	if err != nil {
		t.Fatal(err)
	}
	config.MultiStatements = true
	database, err := mysqlpool.OpenConfig(t.Context(), config)
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	conn, err := database.Conn(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	const many = `WITH RECURSIVE some (n) AS (SELECT 1 UNION ALL
		SELECT n + 1 FROM some WHERE n < 900) SELECT n FROM some`
	for _, query := range []struct {
		text string
		args []any
	}{
		{many, nil}, {many + ` WHERE n > ?`, []any{3}},
		{many + `; SELECT 'a', 'b'; DO 1; ` + many, nil},
	} {
		for _, read := range []int{0, 1, 5} {
			rows, err := conn.QueryContext(t.Context(), query.text,
				query.args...)
			if err != nil {
				t.Fatal(err)
			}
			for range read {
				rows.Next()
			}
			types, err := rows.ColumnTypes()
			if err != nil || types[0].DatabaseTypeName() != "BIGINT" {
				t.Errorf("%v, %v", types, err)
			}
			if err := errors.Join(rows.Close(), rows.Err()); err != nil {
				t.Error(err)
			}
			var next string
			err = conn.QueryRowContext(t.Context(), `SELECT 'next'`).
				Scan(&next)
			if err != nil || next != "next" {
				t.Errorf("%s: then %q, %v", query.text, next, err)
			}
		}
	}
}

// What fails after the rows a caller wanted has failed all the same.
func TestAnErrorInTheRestOfAnAnswerIsReported(t *testing.T) {
	servertest.MySQL(t)
	dsn, _ := servertest.Address(t)
	config, err := mysql.ParseDSN(dsn)
	if err != nil {
		t.Fatal(err)
	}
	config.MultiStatements = true
	database, err := mysqlpool.OpenConfig(t.Context(), config)
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	if _, err := database.Exec(`CREATE TABLE once (id INT PRIMARY KEY);
		INSERT INTO once VALUES (1)`); err != nil {
		t.Fatal(err)
	}
	for query, want := range map[string]uint16{
		`SELECT 1; INSERT INTO once VALUES (1)`: 1062,
		// The 710th row is out of range.
		`WITH RECURSIVE some (n) AS (SELECT 1 UNION ALL SELECT n + 1
			FROM some WHERE n < 900) SELECT EXP(n) FROM some`: 1690,
	} {
		first := database.QueryRow(query).Scan(new(float64))
		rows, err := database.Query(query)
		if err != nil {
			t.Fatal(err)
		}
		if !rows.Next() {
			t.Fatal("no first row")
		}
		for how, err := range map[string]error{
			"QueryRow": first, "Close": rows.Close()} {
			var told *mysql.MySQLError
			if !errors.As(err, &told) || told.Number != want {
				t.Errorf("%s: %s says %v, want error %d", query, how, err,
					want)
			}
		}
	}
	if err := database.Ping(); err != nil {
		t.Error(err)
	}
}

// After a failover the old primary may answer, and only read. A connection
// to it is not used again, but what ran on it is not run again either: a
// part of it may have been saved.
func TestAReadOnlyServerIsLeftAndNothingRunsTwice(t *testing.T) {
	servertest.MySQL(t)
	dsn, _ := servertest.Address(t)
	config, err := mysql.ParseDSN(dsn)
	if err != nil {
		t.Fatal(err)
	}
	config.MultiStatements, config.RejectReadOnly = true, true
	database, err := mysqlpool.OpenConfig(t.Context(), config)
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	database.SetMaxOpenConns(1)
	if _, err := database.Exec(`CREATE TABLE counts (n INT);
		INSERT INTO counts VALUES (0)`); err != nil {
		t.Fatal(err)
	}
	const add = `UPDATE counts SET n = n + 1`
	const batch = add + `; SET SESSION TRANSACTION READ ONLY; ` + add
	for index, work := range []func() error{
		func() error {
			_, err := database.Exec(batch)
			return err
		},
		func() error {
			var none int
			return database.QueryRow(`SELECT 1; ` + batch).Scan(&none)
		},
		func() error {
			conn, err := database.Conn(t.Context())
			if err != nil {
				return err
			}
			defer conn.Close()
			_, err = conn.ExecContext(t.Context(), add+
				`; SET SESSION TRANSACTION READ ONLY`)
			if err != nil {
				return err
			}
			stmt, err := conn.PrepareContext(t.Context(), add+` LIMIT ?`)
			if err != nil {
				return err
			}
			defer stmt.Close()
			_, err = stmt.Exec(1)
			return err
		},
	} {
		var told *mysql.MySQLError
		if err := work(); !errors.As(err, &told) || told.Number != 1792 {
			t.Errorf("%d: err = %v, want the server's own", index, err)
		}
		var count int
		err := database.QueryRow(`SELECT n FROM counts`).Scan(&count)
		if err != nil || count != index*2+1 {
			t.Errorf("%d: count = %d, %v, want %d", index, count, err,
				index*2+1)
		}
		if _, err := database.Exec(add); err != nil {
			t.Errorf("%d: the next one: %v", index, err)
		}
	}
}

// An address may lead to another server later.
func TestEveryConnectionIsToAServerThatWorks(t *testing.T) {
	for version, want := range map[string]bool{
		"8.4.6": true, "5.7.44-log": false} {
		conn, err := mysqlpool.Connect(t.Context(), &oneServer{
			version: version})
		if (err == nil) != want || (conn != nil) != want {
			t.Errorf("%s: %v, %v", version, conn, err)
		}
	}
}

// oneServer answers as a server of a version would.
type oneServer struct {
	driver.Conn
	version string
	read    bool
	buffer  [16]byte // what it answers with, each time
}

func (server *oneServer) Connect(context.Context) (driver.Conn, error) {
	return server, nil
}

func (*oneServer) Driver() driver.Driver { return nil }

func (*oneServer) ExecContext(
	context.Context, string, []driver.NamedValue,
) (driver.Result, error) {
	return driver.RowsAffected(0), nil
}

func (server *oneServer) QueryContext(
	context.Context, string, []driver.NamedValue,
) (driver.Rows, error) {
	return server, nil
}

func (*oneServer) Columns() []string {
	return []string{"version", "page", "ends"}
}
func (*oneServer) Close() error { return nil }

func (server *oneServer) Next(values []driver.Value) error {
	if server.read {
		clear(server.buffer[:])
		return io.EOF
	}
	server.read = true
	length := copy(server.buffer[:], server.version)
	copy(server.buffer[length:], "16384")
	values[0] = server.buffer[:length]
	values[1] = server.buffer[length : length+5]
	values[2] = []byte("0")
	return nil
}
