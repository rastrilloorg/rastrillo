package rastrillo

import (
	"database/sql"

	"amadan.net/rastrillo/rastrillo/background"
	"amadan.net/rastrillo/rastrillo/live"
)

// opened is what Handler opened, closed in two steps so Serve can push
// the next due time between them.
type opened struct {
	live       *live.Hub
	background *background.Group
	db         *sql.DB
}

// stopWork ends Live's streams and stops Background. Live goes first,
// so a test harness that tears down with Handler's close func alone ends
// its streams first; Serve has already closed the hub when shutdown
// began, and Close is idempotent.
func (handles opened) stopWork() {
	if handles.live != nil {
		handles.live.Close()
	}
	if handles.background != nil {
		handles.background.Stop()
	}
}

func (handles opened) closeDB() error {
	if handles.db != nil {
		return handles.db.Close()
	}
	return nil
}

func (handles opened) close() error {
	handles.stopWork()
	return handles.closeDB()
}
