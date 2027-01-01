package db

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
	"time"

	"gorm.io/gorm"
	"gorm.io/plugin/dbresolver"
)

// openWithNote is a database that holds one note, and a connection to it
// from another process that does not wait for a lock.
func openWithNote(t *testing.T) (database *DB, other *sql.Conn) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "app.db")
	database, err := Open(path, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = database.Close() })
	_, err = database.Writer().Exec(
		"CREATE TABLE notes (body TEXT); INSERT INTO notes VALUES ('one')")
	if err != nil {
		t.Fatal(err)
	}
	outside, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = outside.Close() })
	other, err = outside.Conn(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = other.Close() })
	return database, other
}

func countNotes(handle *gorm.DB) (count int64, err error) {
	err = handle.Table("notes").Count(&count).Error
	return count, err
}

// The write lock is asked for on the write pool only. Asked for by the read
// pool too, every transaction that reads would queue behind each write.
func TestReadsGoOnWhileTheWriteLockIsHeld(t *testing.T) {
	database, other := openWithNote(t)
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	handle := database.G.WithContext(ctx)
	read := func(who string) {
		if count, err := countNotes(handle); count != 1 || err != nil {
			t.Errorf("a read while %s writes: %d, %v", who, count, err)
		}
		// The callback runs in a transaction on the read pool.
		err := handle.Clauses(dbresolver.Read).Transaction(
			func(tx *gorm.DB) error {
				count, err := countNotes(tx)
				if count != 1 {
					t.Errorf("while %s writes: %d notes", who, count)
				}
				return err
			})
		if err != nil {
			t.Errorf("a transaction that reads while %s writes: %v", who, err)
		}
	}

	if _, err := other.ExecContext(ctx, "BEGIN IMMEDIATE"); err != nil {
		t.Fatal(err)
	}
	read("another process")
	if _, err := other.ExecContext(ctx, "ROLLBACK"); err != nil {
		t.Fatal(err)
	}

	writing, err := database.Writer().BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = writing.Rollback() }()
	_, err = writing.Exec("INSERT INTO notes VALUES ('two')")
	if err != nil {
		t.Fatal(err)
	}
	read("the app")
}

// GORM's transactions begin on the write pool, so they too have the lock
// from the start.
func TestAGORMTransactionHoldsTheWriteLockFromItsStart(t *testing.T) {
	database, other := openWithNote(t)
	err := database.G.Transaction(func(tx *gorm.DB) error {
		if _, err := countNotes(tx); err != nil {
			return err
		}
		_, err := other.ExecContext(t.Context(), "BEGIN IMMEDIATE")
		if err == nil {
			t.Error("another process took the lock after the read")
			t.Cleanup(func() {
				_, _ = other.ExecContext(context.Background(), "ROLLBACK")
			})
		}
		return tx.Exec("INSERT INTO notes VALUES ('two')").Error
	})
	if err != nil {
		t.Error(err)
	}
}

// The path's own options come first, and the driver takes the first.
func TestAPathCanChooseItsOwnTransactionLock(t *testing.T) {
	path := filepath.Join(t.TempDir(), "app.db")
	database, err := Open("file:"+path+"?_txlock=deferred", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = database.Close() }()
	other, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = other.Close() }()
	writing, err := database.Writer().Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = writing.Rollback() }()
	if _, err := other.Exec("CREATE TABLE notes (body)"); err != nil {
		t.Errorf("a deferred transaction held the lock: %v", err)
	}
}
