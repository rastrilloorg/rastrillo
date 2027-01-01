package passkey

import (
	"database/sql"
	"time"

	"amadan.net/rastrillo/rastrillo/internal/sqliteonly"
)

// Sweep deletes expired challenge rows. Correctness never depends on
// it — takeChallenge checks expiry itself — but DiscoverBegin writes a
// row for anyone who asks, so an app that mounts the discover pair
// must call it on a timer, or the table grows without bound. signin's
// Sweep calls it (secondfactor.Sweep does the same for half-sessions).
func Sweep(db *sql.DB, now time.Time) error {
	if err := sqliteonly.Check(db, "passkey"); err != nil {
		return err
	}
	_, err := db.Exec(
		`DELETE FROM passkey_challenges WHERE expires_at < ?`,
		now.UTC().Format(time.RFC3339))
	return err
}
