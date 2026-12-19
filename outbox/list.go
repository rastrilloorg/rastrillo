package outbox

import (
	"context"
	"database/sql"
	"fmt"
	"slices"
	"time"

	"amadan.net/rastrillo/rastrillo/op"
)

const (
	msgBadState = "Use one of queued, sending, sent, failed, held or " +
		"cancelled."
	msgBadAfter = "Use the next_after value from the previous page."
)

const pageSize = 50

var states = []string{
	"queued", "sending", "sent", "failed", "held", "cancelled",
}

// The rank puts held and failed rows first. The cursor compares the
// whole order key as a row value, so a page starts right after the
// previous one's last row even when created_at ties.
const listSQL = `SELECT id, kind, key, owner, state, attempts, due_at,
		last_error, created_at, finished_at, rank
	FROM (SELECT id, kind, key, coalesce(owner, '') AS owner, state,
			attempts, due_at, coalesce(last_error, '') AS last_error,
			created_at, finished_at,
			CASE WHEN state IN ('held', 'failed') THEN 0 ELSE 1 END AS rank
		FROM rastrillo_outbox
		WHERE (? = '' OR state = ?) AND (? = '' OR kind = ?))
	WHERE ? OR (rank, -created_at, -id) > (?, ?, ?)
	ORDER BY rank, created_at DESC, id DESC
	LIMIT ?`

// position is a row's place in the list's order.
type position struct {
	rank        int
	created, id int64
}

func (box *Box) list(ctx context.Context, in listInput) (Page, error) {
	if in.State != "" && !slices.Contains(states, in.State) {
		return Page{}, op.Invalid{Fields: map[string]string{
			"State": msgBadState,
		}}
	}
	after, first, ok := decodeAfter(in.After)
	if !ok {
		return Page{}, op.Invalid{Fields: map[string]string{
			"After": msgBadAfter,
		}}
	}
	// One row more than a page, to know whether another page follows.
	rows, err := box.database.Reader().QueryContext(ctx, listSQL,
		in.State, in.State, in.Kind, in.Kind, first, after.rank,
		-after.created, -after.id, pageSize+1)
	if err != nil {
		return Page{}, fmt.Errorf("outbox: list: %w", err)
	}
	entries, last, err := box.scanEntries(rows)
	if err != nil {
		return Page{}, fmt.Errorf("outbox: list: %w", err)
	}
	page := Page{Items: entries}
	if len(entries) > pageSize {
		page.Items = entries[:pageSize]
		next := encodeAfter(last[pageSize-1])
		page.NextAfter = &next
	}
	return page, nil
}

func (box *Box) scanEntries(rows *sql.Rows) ([]Entry, []position, error) {
	defer rows.Close()
	box.mu.Lock()
	handled := map[string]bool{}
	for name := range box.kinds {
		handled[name] = true
	}
	box.mu.Unlock()
	entries, places := []Entry{}, []position{}
	for rows.Next() {
		var entry Entry
		var place position
		var due, created int64
		var finished sql.NullInt64
		err := rows.Scan(&entry.ID, &entry.Kind, &entry.Key, &entry.Owner,
			&entry.State, &entry.Attempts, &due, &entry.LastError,
			&created, &finished, &place.rank)
		if err != nil {
			return nil, nil, err
		}
		entry.DueAt = time.Unix(due, 0).UTC()
		entry.CreatedAt = time.Unix(created, 0).UTC()
		if finished.Valid {
			at := time.Unix(finished.Int64, 0).UTC()
			entry.FinishedAt = &at
		}
		entry.Handled = handled[entry.Kind]
		place.created, place.id = created, entry.ID
		entries = append(entries, entry)
		places = append(places, place)
	}
	return entries, places, rows.Err()
}

// encodeAfter puts the rank, one digit, before op's cursor, which
// carries only created_at and id.
func encodeAfter(at position) string {
	created := time.Unix(at.created, 0).UTC().Format(time.RFC3339)
	return fmt.Sprint(at.rank) + op.EncodeCursor(created, at.id)
}

// decodeAfter reads a cursor from encodeAfter; the empty one is the
// first page.
func decodeAfter(after string) (at position, first, ok bool) {
	if after == "" {
		return position{}, true, true
	}
	switch after[0] {
	case '0':
	case '1':
		at.rank = 1
	default:
		return position{}, false, false
	}
	created, id, ok := op.DecodeCursor(after[1:])
	// A rank with no cursor after it reads as op's first page, which
	// encodeAfter never makes.
	if !ok || id == 0 {
		return position{}, false, false
	}
	when, err := time.Parse(time.RFC3339, created)
	if err != nil {
		return position{}, false, false
	}
	at.created, at.id = when.Unix(), id
	return at, false, true
}
