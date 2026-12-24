package sessions

import "time"

// sweepEnded deletes the rows that ended before now, but not one that a
// live session was copied from, whether directly or through more copies.
// Signing out finds copies by the rows between (revokeTree), so without
// that row a live copy would survive it. It starts from the ended rows
// with a live copy, because there are few: starting from every live copy
// took ten times as long on 100,000 rows, half of them copies.
const sweepEnded = `WITH RECURSIVE needed(hash) AS (
		SELECT token_hash FROM sessions AS ended
		WHERE expires_at < ?1 AND EXISTS (SELECT 1 FROM sessions
			WHERE parent_hash = ended.token_hash AND expires_at >= ?1)
		UNION SELECT parent_hash FROM sessions, needed
		WHERE token_hash = needed.hash AND parent_hash <> '')
	DELETE FROM sessions WHERE expires_at < ?1
	AND token_hash NOT IN (SELECT hash FROM needed)`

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
	_, err := store.cfg.DB.Exec(sweepEnded,
		now.UTC().Format(time.RFC3339))
	return err
}
