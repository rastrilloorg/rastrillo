package outbox

import (
	"os"
	"sync"
	"testing"
	"time"

	"amadan.net/rastrillo/rastrillo/db"
	"amadan.net/rastrillo/rastrillo/db/mysqldb"
	"amadan.net/rastrillo/rastrillo/db/postgresdb"
	"amadan.net/rastrillo/rastrillo/dbtest"
	"amadan.net/rastrillo/rastrillo/dialect"
	"amadan.net/rastrillo/rastrillo/internal/servertest"
	"amadan.net/rastrillo/rastrillo/migrate"
)

var template = dbtest.FromSet(Schema)

// address is where a fresh migrated database is, on the server there is or
// in a SQLite file.
func address(t *testing.T) string {
	t.Helper()
	at, ok := servertest.Address(t)
	if !ok {
		return template.Path(t)
	}
	_, err := migrate.Apply(t.Context(), open(t, at), Schema)
	if err != nil {
		t.Fatal(err)
	}
	return at
}

// open opens a database as an app would.
func open(t *testing.T, at string) *db.DB {
	t.Helper()
	var database *db.DB
	var err error
	switch servertest.Server() {
	case dialect.MySQL:
		database, err = mysqldb.Open(t.Context(), at, nil)
	case dialect.Postgres:
		database, err = postgresdb.Open(t.Context(), at, nil)
	default:
		database, err = db.Open(at, nil)
	}
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { database.Close() })
	return database
}

// on is a test's own statement for the database there is.
func on(query string) string { return servertest.Server().SQL(query) }

func TestMain(main *testing.M) {
	code := main.Run()
	template.Remove()
	os.Exit(code)
}

// clock is a fake time source.
type clock struct {
	mu  sync.Mutex
	now time.Time
}

func (clk *clock) Now() time.Time {
	clk.mu.Lock()
	defer clk.mu.Unlock()
	return clk.now
}

func (clk *clock) Advance(step time.Duration) {
	clk.mu.Lock()
	defer clk.mu.Unlock()
	clk.now = clk.now.Add(step)
}

// newBox returns a Box over a fresh migrated database and its clock.
func newBox(t *testing.T) (*Box, *db.DB, *clock) {
	t.Helper()
	database := open(t, address(t))
	clk := &clock{now: time.Unix(1700000000, 0)}
	box, err := New(database, Config{Now: clk.Now})
	if err != nil {
		t.Fatal(err)
	}
	return box, database, clk
}
