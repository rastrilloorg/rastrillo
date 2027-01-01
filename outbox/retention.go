package outbox

import (
	"context"
	"fmt"
	"time"

	"amadan.net/rastrillo/rastrillo/dialect"
)

const (
	keepFinished = 30 * 24 * time.Hour
	// deletePerPass keeps each minute's delete short, so it never holds
	// the write lock for long behind a backlog.
	deletePerPass = 500
)

// deleteFinished deletes up to deletePerPass sent or cancelled rows that
// finished keepFinished ago or more, and reports how many it deleted.
// Failed and held rows wait for a person.
func (box *Box) deleteFinished(ctx context.Context) (int64, error) {
	cutoff := box.now().Add(-keepFinished).Unix()
	query := `DELETE FROM rastrillo_outbox WHERE id IN (
		SELECT id FROM rastrillo_outbox
		WHERE state IN ('sent', 'cancelled') AND finished_at <= ?
		LIMIT ?)`
	if box.on == dialect.MySQL {
		query = `DELETE FROM rastrillo_outbox
			WHERE state IN ('sent', 'cancelled') AND finished_at <= ?
			LIMIT ?`
	}
	deleted, err := box.change(ctx, query, cutoff, deletePerPass)
	if err != nil {
		return 0, fmt.Errorf("outbox: delete finished rows: %w", err)
	}
	return deleted, nil
}
