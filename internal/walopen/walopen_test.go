package walopen_test

import (
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"amadan.net/rastrillo/rastrillo"
	"amadan.net/rastrillo/rastrillo/db"
	"amadan.net/rastrillo/rastrillo/internal/walopen"
)

// openers are the two ways an app opens its database.
var openers = map[string]func(path string) (func() error, error){
	"db.Open": func(path string) (func() error, error) {
		database, err := db.Open(path, nil)
		if err != nil {
			return nil, err
		}
		return database.Close, nil
	},
	"rastrillo.OpenDB": func(path string) (func() error, error) {
		database, err := rastrillo.OpenDB(path, nil)
		if err != nil {
			return nil, err
		}
		return database.Close, nil
	},
}

// lockNew is another process in its first write to a new database, which
// is not in WAL mode yet.
func lockNew(t *testing.T) (path string, holder *sql.DB) {
	t.Helper()
	path = filepath.Join(t.TempDir(), "app.db")
	holder, err := sql.Open("sqlite", path+"?_pragma=busy_timeout(5000)")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = holder.Close() })
	holder.SetMaxOpenConns(1)
	_, err = holder.Exec("BEGIN IMMEDIATE; CREATE TABLE notes (body TEXT)")
	if err != nil {
		t.Fatal(err)
	}
	return path, holder
}

// SQLite answers the switch to WAL with "database is locked" at once
// here, without waiting out the busy timeout. The other process commits
// only when that has happened.
func TestTwoFirstStartsOnANewDatabaseBothOpenIt(t *testing.T) {
	for name, open := range openers {
		t.Run(name, func(t *testing.T) {
			path, holder := lockNew(t)
			attempts := 0
			walopen.BeforeEachRetry(t, func() {
				if attempts++; attempts > 1 {
					return
				}
				if _, err := holder.Exec("COMMIT"); err != nil {
					t.Error(err)
				}
			})
			closeOpened, err := open(path)
			if err != nil {
				t.Fatalf("during another first start: %v", err)
			}
			if attempts == 0 {
				t.Error("the database was never found locked")
			}
			// Byte 18 of the file's header is 2 in WAL mode. The holder's
			// connection would report the mode it opened with.
			header, err := os.ReadFile(path)
			if err != nil || len(header) < 19 || header[18] != 2 {
				t.Errorf("the database is not in WAL mode (%v)", err)
			}
			if err := closeOpened(); err != nil {
				t.Error(err)
			}
		})
	}
}

// lockedError is the driver's own, from an attempt on a locked database.
func lockedError(t *testing.T) error {
	t.Helper()
	path, _ := lockNew(t)
	database, err := sql.Open("sqlite", path+"?_pragma=journal_mode(WAL)")
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	err = database.Ping()
	if err == nil || !strings.Contains(err.Error(), "database is locked") {
		t.Fatalf("Ping = %v, want database is locked", err)
	}
	return err
}

// A lock that is never let go must end the start with SQLite's own words,
// not hang it. An attempt takes no time when SQLite refuses at once, and
// the whole busy timeout when it waits; the clock here is synctest's.
func TestPingGivesUpOnALockThatStays(t *testing.T) {
	lock := lockedError(t)
	const almost = walopen.Patience - walopen.Pause
	for name, test := range map[string]struct {
		attempts []time.Duration // the last one repeats
		want     time.Duration
	}{
		"refused at once": {[]time.Duration{0}, walopen.Patience},
		"one long wait": {
			[]time.Duration{walopen.Patience}, walopen.Patience},
		"a long wait just before the end": {
			[]time.Duration{almost - walopen.Pause, walopen.Patience},
			almost + walopen.Patience},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				started, left := time.Now(), test.attempts
				err := walopen.Retry(func() error {
					time.Sleep(left[0])
					left = left[min(1, len(left)-1):]
					return lock
				})
				if !errors.Is(err, lock) {
					t.Errorf("Ping = %v, want SQLite's own error", err)
				}
				if took := time.Since(started); took != test.want {
					t.Errorf("gave up after %v, want %v", took, test.want)
				}
			})
		})
	}
}

// Any other failure is not worth waiting for.
func TestPingReturnsAnotherErrorAtOnce(t *testing.T) {
	attempts, failure := 0, errors.New("the disk is gone")
	err := walopen.Retry(func() error {
		attempts++
		return failure
	})
	if !errors.Is(err, failure) || attempts != 1 {
		t.Errorf("Ping = %v after %d attempts, want the error after one",
			err, attempts)
	}
}
