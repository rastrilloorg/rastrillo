package migrate

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

// lockedStart is a start whose database another process is migrating.
type lockedStart struct {
	app    WriterSource
	holder *sql.Conn
}

// openPool opens the database as db.Open does, without GORM, whose cache
// starts a goroutine that never ends, which synctest does not allow.
func openPool(t *testing.T, path string) WriterSource {
	t.Helper()
	writer, err := sql.Open("sqlite", path+"?_pragma=busy_timeout(5000)"+
		"&_pragma=journal_mode(WAL)&_pragma=foreign_keys(1)")
	if err != nil {
		t.Fatal(err)
	}
	writer.SetMaxOpenConns(1)
	if err := writer.PingContext(t.Context()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { writer.Close() })
	return Pool(writer)
}

// holdLock opens a database, new unless ledger is set, and takes its write
// lock from a connection of its own. It belongs in a synctest bubble,
// where SQLite's waiting and ours take no real time.
func holdLock(t *testing.T, ledger bool) lockedStart {
	t.Helper()
	path := filepath.Join(t.TempDir(), "app.db")
	start := lockedStart{app: openPool(t, path)}
	conn, err := openPool(t, path).Writer().Conn(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	start.holder = conn
	if ledger {
		start.other(t, LedgerDDL)
	}
	start.other(t, "BEGIN IMMEDIATE")
	return start
}

func (start lockedStart) other(t *testing.T, statement string) {
	t.Helper()
	_, err := start.holder.ExecContext(context.Background(), statement)
	if err != nil {
		t.Errorf("the other process: %s: %v", statement, err)
	}
}

var eight = []string{"one", "two", "three", "four", "five", "six",
	"seven", "eight"}

// Eight migrations of 25 seconds each take far longer than any one wait.
// Each that the first start records is proof that it gets on.
func TestASecondStartWaitsAsLongAsTheFirstGetsOn(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		start := holdLock(t, true)
		schema := set("app")
		for _, name := range eight {
			schema.Add(Migration{ID: name, SQL: "CREATE TABLE " + name +
				" (body TEXT);"})
		}
		go func() {
			for _, migration := range schema.All() {
				select {
				case <-t.Context().Done():
					return
				case <-time.After(25 * time.Second):
				}
				start.other(t, migration.SQL+
					"INSERT INTO rastrillo_migrations VALUES ('"+
					migration.ID+"', 'now', '"+Checksum(migration.SQL)+"');"+
					"COMMIT; BEGIN IMMEDIATE;")
			}
			start.other(t, "COMMIT")
		}()
		res, err := Apply(t.Context(), start.app, schema)
		if err != nil {
			t.Fatalf("the second start gave up: %v", err)
		}
		if res.Skipped+len(res.Applied) != len(eight) {
			t.Errorf("got %+v, want all eight there", res)
		}
	})
}

func TestAStartGivesUpOnALockThatRecordsNothingFor30Seconds(t *testing.T) {
	for _, ledger := range []bool{false, true} {
		synctest.Test(t, func(t *testing.T) {
			start := holdLock(t, ledger)
			began := time.Now()
			_, err := Apply(t.Context(), start.app, set("app", Migration{
				ID: "0001_init", SQL: raceInit}))
			waited := time.Since(began)
			if err == nil ||
				!strings.Contains(err.Error(), "another process holds") ||
				!strings.Contains(err.Error(), "database is locked") {
				t.Errorf("ledger %t: got %v, want it to say that another "+
					"process holds the lock", ledger, err)
			}
			if waited < 30*time.Second || waited > 31*time.Second {
				t.Errorf("ledger %t: waited %s, want 30 seconds",
					ledger, waited)
			}
		})
	}
}

// SQLite's own wait does not end with the context, so a stop during a
// start hung until the busy timeout was over.
func TestACancelledStartStopsWaitingForTheLockAtOnce(t *testing.T) {
	for _, ledger := range []bool{false, true} {
		synctest.Test(t, func(t *testing.T) {
			start := holdLock(t, ledger)
			ctx, cancel := context.WithTimeout(t.Context(), time.Second)
			defer cancel()
			began := time.Now()
			_, err := Apply(ctx, start.app, set("app", Migration{
				ID: "0001_init", SQL: raceInit}))
			if !errors.Is(err, context.DeadlineExceeded) {
				t.Errorf("ledger %t: got %v, want the context's error",
					ledger, err)
			}
			waited := time.Since(began)
			if waited > 1100*time.Millisecond {
				t.Errorf("ledger %t: stopped after %s, want 1 second",
					ledger, waited)
			}
		})
	}
}

// The wait turns SQLite's own off. A migration that ran without it would
// fail at the first lock it met.
func TestAMigrationRunsWithTheBusyTimeoutTheAppChose(t *testing.T) {
	timeout := 0
	_, err := Apply(t.Context(), openDB(t), set("app", Migration{
		ID: "0001_look", Fn: func(ctx context.Context, conn Tx) error {
			return conn.QueryRowContext(ctx, "PRAGMA busy_timeout").
				Scan(&timeout)
		}}))
	if err != nil || timeout != 5000 {
		t.Errorf("busy_timeout = %d, %v; want 5000", timeout, err)
	}
}
