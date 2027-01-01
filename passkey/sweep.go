package passkey

import (
	"database/sql"
	"time"

	"amadan.net/rastrillo/rastrillo/internal/sqliteonly"
)

// keptFor is how much longer than it lasts a spent challenge is kept, in
// seconds, in case SQLite's clock is set back.
const keptFor = 10 * 60

// Sweep deletes expired challenge rows, which nothing can use, since every
// finish checks that itself. A ceremony nobody finished leaves its row, and
// so does each sign-in by DiscoverFinish, so call it on a timer, or the
// tables grow for as long as people sign in. signin's Sweep calls it
// (secondfactor.Sweep does the same for half-sessions). The ones
// DiscoverFinish leaves go by SQLite's clock and not by now.
func Sweep(db *sql.DB, now time.Time) error {
	if err := sqliteonly.Check(db, "passkey"); err != nil {
		return err
	}
	_, err := db.Exec(
		`DELETE FROM passkey_challenges WHERE expires_at < ?`,
		now.UTC().Format(time.RFC3339))
	if err != nil {
		return err
	}
	_, err = db.Exec(`DELETE FROM passkey_discover_spent
		WHERE expires < unixepoch() - ?`, keptFor)
	return err
}
