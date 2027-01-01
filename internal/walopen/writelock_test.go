package walopen_test

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
	"time"

	"amadan.net/rastrillo/rastrillo"
	"amadan.net/rastrillo/rastrillo/db"
	"amadan.net/rastrillo/rastrillo/dbtest"
	"amadan.net/rastrillo/rastrillo/internal/walopen"
)

// writePools are the connection that each opener writes through.
var writePools = map[string]func(t *testing.T, path string) *sql.DB{
	"db.Open": func(t *testing.T, path string) *sql.DB {
		database, err := db.Open(path, nil)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = database.Close() })
		return database.Writer()
	},
	"rastrillo.OpenDB": func(t *testing.T, path string) *sql.DB {
		database, err := rastrillo.OpenDB(path, nil)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = database.Close() })
		return database
	},
	"dbtest": func(t *testing.T, path string) *sql.DB {
		template := dbtest.New(func(built string) error {
			database, err := rastrillo.OpenDB(built, nil)
			if err != nil {
				return err
			}
			return database.Close()
		})
		t.Cleanup(template.Remove)
		return template.Open(t)
	},
}

// eachPool runs test on every opener's write pool, with a table of notes
// and another process's connection to the same file.
func eachPool(
	t *testing.T, test func(t *testing.T, pool *sql.DB, other *sql.Conn),
) {
	for name, open := range writePools {
		t.Run(name, func(t *testing.T) {
			pool := open(t, filepath.Join(t.TempDir(), "app.db"))
			_, err := pool.Exec("CREATE TABLE notes (body TEXT)")
			if err != nil {
				t.Fatal(err)
			}
			test(t, pool, otherProcess(t, pool))
		})
	}
}

// otherProcess is a connection that does not wait for a lock, so that a
// lock it cannot have is one the app holds.
func otherProcess(t *testing.T, pool *sql.DB) *sql.Conn {
	t.Helper()
	var path string
	err := pool.QueryRow("SELECT file FROM pragma_database_list " +
		"WHERE name = 'main'").Scan(&path)
	if err != nil {
		t.Fatal(err)
	}
	database, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = database.Close() })
	conn, err := database.Conn(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	return conn
}

func execute(t *testing.T, conn *sql.Conn, statement string) {
	t.Helper()
	_, err := conn.ExecContext(context.Background(), statement)
	if err != nil {
		t.Errorf("%s: %v", statement, err)
	}
}

// addNote is a transaction that reads before it writes, with between run
// after the read.
func addNote(pool *sql.DB, between func()) error {
	transaction, err := pool.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = transaction.Rollback() }()
	var count int
	err = transaction.QueryRow("SELECT count(*) FROM notes").Scan(&count)
	if err != nil {
		return err
	}
	between()
	_, err = transaction.Exec("INSERT INTO notes VALUES ('kept')")
	if err != nil {
		return err
	}
	return transaction.Commit()
}

// Litestream takes the write lock from another process while it copies the
// WAL. Between a transaction's read and its first write, that made SQLite
// refuse the write at once, whatever the busy timeout.
func TestNoOtherProcessWritesBetweenAReadAndItsWrite(t *testing.T) {
	eachPool(t, func(t *testing.T, pool *sql.DB, other *sql.Conn) {
		err := addNote(pool, func() {
			_, err := other.ExecContext(t.Context(), "BEGIN IMMEDIATE")
			if err == nil {
				t.Cleanup(func() { execute(t, other, "ROLLBACK") })
			} else if !walopen.Locked(err) {
				t.Errorf("the other process: %v", err)
			}
		})
		if err != nil {
			t.Errorf("the transaction that read first: %v", err)
		}
	})
}

func TestATransactionWaitsForAnotherProcessToFinishWriting(t *testing.T) {
	eachPool(t, func(t *testing.T, pool *sql.DB, other *sql.Conn) {
		execute(t, other, "BEGIN IMMEDIATE")
		done := make(chan struct{})
		go func() {
			defer close(done)
			time.Sleep(100 * time.Millisecond)
			execute(t, other, "ROLLBACK")
		}()
		if err := addNote(pool, func() {}); err != nil {
			t.Errorf("the transaction did not wait for the lock: %v", err)
		}
		<-done
	})
}

// A lock that outlasts the busy timeout stops a transaction before any of
// it has run, and leaves the connection fit for the next one.
func TestALockThatIsNeverReleasedStopsATransactionAtItsStart(t *testing.T) {
	eachPool(t, func(t *testing.T, pool *sql.DB, other *sql.Conn) {
		if _, err := pool.Exec("PRAGMA busy_timeout = 20"); err != nil {
			t.Fatal(err)
		}
		execute(t, other, "BEGIN IMMEDIATE")
		transaction, err := pool.Begin()
		if err == nil {
			_ = transaction.Rollback()
		}
		if !walopen.Locked(err) {
			t.Errorf("Begin: %v, want it to say the database is locked", err)
		}
		execute(t, other, "ROLLBACK")
		if err := addNote(pool, func() {}); err != nil {
			t.Errorf("the next transaction: %v", err)
		}
	})
}

// A transaction that says it only reads needs no write lock.
func TestAReadOnlyTransactionDoesNotWaitForTheLock(t *testing.T) {
	eachPool(t, func(t *testing.T, pool *sql.DB, other *sql.Conn) {
		if _, err := pool.Exec("PRAGMA busy_timeout = 0"); err != nil {
			t.Fatal(err)
		}
		execute(t, other, "BEGIN IMMEDIATE")
		defer execute(t, other, "ROLLBACK")
		transaction, err := pool.BeginTx(
			t.Context(), &sql.TxOptions{ReadOnly: true})
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = transaction.Rollback() }()
		var count int
		err = transaction.QueryRow("SELECT count(*) FROM notes").Scan(&count)
		if err != nil {
			t.Errorf("read while another process writes: %v", err)
		}
	})
}
