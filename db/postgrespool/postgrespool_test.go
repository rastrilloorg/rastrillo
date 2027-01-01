package postgrespool_test

import (
	"context"
	"database/sql"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"amadan.net/rastrillo/rastrillo/db/postgrespool"
	"amadan.net/rastrillo/rastrillo/dialect"
	"amadan.net/rastrillo/rastrillo/internal/servertest"
)

func TestOnlyNewEnoughPostgresIsSupported(t *testing.T) {
	for version, want := range map[int]bool{
		150000: true, 180007: true, 149999: false, 0: false} {
		if err := postgrespool.Supported(version); (err == nil) != want {
			t.Errorf("supported(%d) = %v", version, err)
		}
	}
}

func open(t *testing.T, dsn string) *sql.DB {
	t.Helper()
	database, err := postgrespool.Open(context.Background(), dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { database.Close() })
	return database
}

func TestAConnectionHasTheSettingsPackagesRelyOn(t *testing.T) {
	// What an app might ask for must not undo any of them.
	database := open(t, servertest.Postgres(t)+
		"&timezone=Asia%2FTokyo&client_encoding=LATIN1")
	on, err := dialect.Of(database)
	if err != nil || on != dialect.Postgres {
		t.Errorf("Of = %v, %v", on, err)
	}
	var zone, encoding, word string
	err = database.QueryRow(`SELECT current_setting('TimeZone'),
		current_setting('client_encoding'), $1::text`, "é🌾").
		Scan(&zone, &encoding, &word)
	if err != nil {
		t.Fatal(err)
	}
	var at time.Time
	err = database.QueryRow(`SELECT '2026-07-01 13:00+01'::timestamptz`).
		Scan(&at)
	if err != nil || at.Location() != time.UTC || at.Hour() != 12 {
		t.Errorf("read the time %v, %v; want 12:00 UTC", at, err)
	}
	if zone != "UTC" || encoding != "UTF8" || word != "é🌾" {
		t.Errorf("zone %q, encoding %q, read %q", zone, encoding, word)
	}
}

func TestAPoolOpenedElsewhereIsRefused(t *testing.T) {
	database, err := sql.Open("pgx", servertest.Postgres(t))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	_, err = dialect.Of(database)
	if err == nil || !strings.Contains(err.Error(), "db/postgrespool") {
		t.Errorf("Of = %v, want an error naming db/postgrespool", err)
	}
}

func TestADuplicateIsRecognised(t *testing.T) {
	database := open(t, servertest.Postgres(t))
	_, err := database.Exec(`CREATE TABLE once (id INT PRIMARY KEY);
		INSERT INTO once VALUES (1)`)
	if err != nil {
		t.Fatal(err)
	}
	_, err = database.Exec(`INSERT INTO once VALUES (1)`)
	if !dialect.Duplicate(err) || dialect.Retryable(err) {
		t.Errorf("Duplicate(%v) = false", err)
	}
}

func TestOpenReportsAServerThatIsNotThere(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, err := postgrespool.Open(ctx, "postgres://app:hunter2@127.0.0.1:1/app")
	if err == nil {
		t.Fatal("no error")
	}
	if strings.Contains(err.Error(), "hunter2") {
		t.Errorf("the error shows the password: %v", err)
	}
}

// An address may lead to another server later, or to another database.
func TestEveryConnectionIsToOneThatWorks(t *testing.T) {
	address, err := url.Parse(servertest.Postgres(t))
	if err != nil {
		t.Fatal(err)
	}
	admin := open(t, address.String())
	name := strings.TrimPrefix(address.Path, "/") + "_other"
	run := func(statement string) {
		t.Helper()
		if _, err := admin.Exec(statement); err != nil {
			t.Fatal(err)
		}
	}
	run(`CREATE DATABASE ` + name)
	t.Cleanup(func() { run(`DROP DATABASE IF EXISTS ` + name) })
	address.Path = "/" + name
	database := open(t, address.String())
	database.SetMaxIdleConns(0)
	run(`DROP DATABASE ` + name + ` WITH (FORCE)`)
	run(`CREATE DATABASE ` + name + ` TEMPLATE template0
		ENCODING 'LATIN1' LOCALE 'C'`)
	err = database.Ping()
	if err == nil || !strings.Contains(err.Error(), "LATIN1") {
		t.Errorf("err = %v, want one about LATIN1", err)
	}
	database.Close()
}

// A hook of the app's own runs on each connection before ours.
func TestNothingAnAppSetsUndoesTheSettings(t *testing.T) {
	config, err := pgx.ParseConfig(servertest.Postgres(t))
	if err != nil {
		t.Fatal(err)
	}
	config.RuntimeParams = nil // which an app may do
	config.AfterConnect = func(ctx context.Context, conn *pgconn.PgConn) error {
		return conn.Exec(ctx, `SET client_encoding = 'LATIN1';
			SET timezone = 'Asia/Tokyo'; SET search_path = 'mine';
			SET standard_conforming_strings = off`).Close()
	}
	database, err := postgrespool.OpenConfig(context.Background(), config)
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	database.SetMaxIdleConns(0) // a new connection for each statement
	for setting, want := range map[string]string{
		"client_encoding": "UTF8", "timezone": "UTC", "search_path": "mine",
		"standard_conforming_strings": "on",
	} {
		var got string
		err := database.QueryRow(`SELECT current_setting($1)`, setting).
			Scan(&got)
		if err != nil || got != want {
			t.Errorf("%s = %q, %v, want %q", setting, got, err, want)
		}
	}
}
