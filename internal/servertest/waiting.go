package servertest

import (
	"database/sql"
	"testing"
	"time"

	"amadan.net/rastrillo/rastrillo/dialect"
)

// Waiting returns once count connections to the database wait for a lock
// another has, so that a test need not guess how long that takes. It stops
// early when done says that what would have waited is over.
func Waiting(
	t testing.TB, database *sql.DB, count int, done func() bool,
) {
	t.Helper()
	// Not innodb_trx, which stays as it was while it is read this often.
	query := `SELECT COUNT(DISTINCT requesting_engine_transaction_id)
		FROM performance_schema.data_lock_waits
		JOIN performance_schema.threads ON thread_id = requesting_thread_id
		WHERE processlist_db = DATABASE()`
	if Server() == dialect.Postgres {
		query = `SELECT COUNT(*) FROM pg_stat_activity
			WHERE datname = current_database() AND wait_event_type = 'Lock'`
	}
	for end := time.Now().Add(20 * time.Second); !done(); {
		var waiting int
		err := database.QueryRow(query).Scan(&waiting)
		if err != nil || time.Now().After(end) {
			t.Errorf("%d wait for a lock, want %d: %v", waiting, count, err)
			return
		}
		if waiting >= count {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
}
