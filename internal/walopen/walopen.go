// Package walopen names an app's SQLite database to the driver, and makes
// the first connection to one whose DSN switches it to WAL.
package walopen

import (
	"database/sql"
	"errors"
	"strings"
	"time"

	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"
)

const (
	// patience is the busy timeout every DSN here sets, so that a start
	// waits as long for this lock as for any other.
	patience = 5 * time.Second

	// pause is short beside the lock it waits for, one commit in a
	// database that is new.
	pause = 10 * time.Millisecond
)

// Ping is database.Ping, started again for 5 seconds while the database
// is locked. SQLite needs the file to itself to switch it to WAL, and when
// another process is writing it answers that switch with SQLITE_BUSY at
// once, whatever the busy timeout. So of two first starts on a new
// database, one stopped.
//
// An attempt can itself wait out the busy timeout. One that begins just
// before the 5 seconds are over makes it 10 in all.
func Ping(database *sql.DB) error { return retry(database.Ping) }

func retry(ping func() error) error {
	deadline := time.Now().Add(patience)
	for {
		err := ping()
		if !Locked(err) || !time.Now().Before(deadline) {
			return err
		}
		sleep(pause)
	}
}

// sleep is a variable so that a test can let the lock go between two
// attempts.
var sleep = time.Sleep

// Locked reports whether another connection's lock stopped a statement. It
// looks at the text too, for an app that opens its database with another
// driver and passes it to migrate.
func Locked(err error) bool {
	var failure *sqlite.Error
	if errors.As(err, &failure) {
		return failure.Code()&0xff == sqlite3.SQLITE_BUSY
	}
	return err != nil && strings.Contains(err.Error(), "database is locked")
}
