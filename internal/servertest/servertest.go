// Package servertest gives a test a database of its own on the MySQL or
// Postgres server hack/databases.sh runs.
package servertest

import (
	"context"
	"crypto/rand"
	"database/sql"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/go-sql-driver/mysql"
	_ "github.com/jackc/pgx/v5/stdlib"
)

// The variables name a server a test may make and drop databases on.
const (
	mysqlServer    = "RASTRILLO_TEST_MYSQL"
	postgresServer = "RASTRILLO_TEST_POSTGRES"
)

// MySQL returns the DSN of a new, empty database, dropped when the test
// ends. It skips the test when there is no server.
func MySQL(t testing.TB) string {
	t.Helper()
	config, err := mysql.ParseDSN(server(t, mysqlServer))
	if err != nil {
		t.Fatal(err)
	}
	name := databaseName()
	admin := config.FormatDSN()
	// A collation that ignores case, as MySQL's own default does, so a
	// table that forgets to choose its own is caught.
	run(t, "mysql", admin, "CREATE DATABASE "+name+
		" CHARACTER SET utf8mb4 COLLATE utf8mb4_0900_ai_ci")
	t.Cleanup(func() { run(t, "mysql", admin, "DROP DATABASE "+name) })
	config.DBName = name
	return config.FormatDSN()
}

// Postgres is MySQL for Postgres.
func Postgres(t testing.TB) string {
	t.Helper()
	admin := server(t, postgresServer)
	at, err := url.Parse(admin)
	if err != nil {
		t.Fatal(err)
	}
	name := databaseName()
	run(t, "pgx", admin, "CREATE DATABASE "+name)
	t.Cleanup(func() {
		run(t, "pgx", admin, "DROP DATABASE "+name+" WITH (FORCE)")
	})
	at.Path = "/" + name
	return at.String()
}

func server(t testing.TB, variable string) string {
	t.Helper()
	address := os.Getenv(variable)
	if address == "" {
		t.Skipf("no %s; run make database-<server>", variable)
	}
	return address
}

// databaseName starts with rastrillo_test_, so nothing else on the
// server can be mistaken for a leftover.
func databaseName() string {
	return "rastrillo_test_" + strings.ToLower(rand.Text())
}

func run(t testing.TB, driver, dsn, statement string) {
	t.Helper()
	database, err := sql.Open(driver, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	if _, err := database.ExecContext(ctx, statement); err != nil {
		t.Fatalf("%s: %v", statement, err)
	}
}
