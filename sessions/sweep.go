package sessions

import (
	"context"
	"database/sql"
	"time"

	"amadan.net/rastrillo/rastrillo/dialect"
)

// Sweep deletes expired session rows, except one that still joins a live
// copy to its original; that one goes when the copy has ended.
// Correctness never depends on Sweep: From and lookup check expiry
// themselves. Its job is keeping abandoned sessions from accumulating for
// the life of the instance. Call it from boot, a sidecar pass, or not at
// all.
//
// It compares expires_at as text, so rows from the app's own SQL need the
// format this package writes: UTC, whole seconds, ending in Z.
func (store *Sessions) Sweep(now time.Time) error {
	if store.cfg.Signed != nil {
		return nil
	}
	at := now.UTC().Format(time.RFC3339)
	if store.on == dialect.SQLite {
		_, err := store.cfg.DB.Exec(store.sql.sweep, at)
		return err
	}
	for {
		// The name is no subject's: two instances may sweep at once.
		result, err := store.alone("", func(
			ctx context.Context, tx dialect.Tx,
		) (sql.Result, error) {
			return tx.ExecContext(ctx, store.sql.sweep, at)
		})
		if err != nil {
			return err
		}
		if deleted, err := result.RowsAffected(); err != nil || deleted == 0 {
			return err
		}
	}
}

// perPart is how many sessions a sweep deletes at a time on a server, so
// that nobody waits behind a backlog.
const perPart = 500
