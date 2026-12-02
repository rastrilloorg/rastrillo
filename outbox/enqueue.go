package outbox

import (
	"encoding/json"
	"errors"
	"fmt"
	"sync/atomic"
	"time"

	"gorm.io/gorm"

	"amadan.net/rastrillo/rastrillo/carlos"
)

// maxKey is the longest key, in bytes.
const maxKey = 200

// Option adjusts one Enqueue.
type Option func(*enqueueOptions)

type enqueueOptions struct {
	owner string
	at    time.Time
}

// Owner records the subject the delivery is about, so a future erasure
// of that person can delete the row.
func Owner(subject string) Option {
	return func(opts *enqueueOptions) { opts.owner = subject }
}

// At delays the first send until when. It may be at most carlos.MaxAhead
// from now, the furthest the platform schedules a timer.
func At(when time.Time) Option {
	return func(opts *enqueueOptions) { opts.at = when }
}

// Enqueue writes a queued row for payload in tx, so it commits or rolls
// back with the caller's own changes; use [Box.Transaction] to get a tx
// and a kick of the drain after commit. key is unique within the kind:
// a second Enqueue of the same key changes nothing and returns
// created == false, which makes retrying the caller's whole operation
// safe.
func (queue *Queue[T]) Enqueue(
	tx *gorm.DB, key string, payload T, options ...Option,
) (created bool, err error) {
	var opt enqueueOptions
	for _, apply := range options {
		apply(&opt)
	}
	switch {
	case key == "":
		return false, errors.New("outbox: empty key")
	case len(key) > maxKey:
		return false, fmt.Errorf("outbox: key is %d bytes, over %d",
			len(key), maxKey)
	}
	now := queue.box.now()
	due := now
	if !opt.at.IsZero() {
		if opt.at.After(now.Add(carlos.MaxAhead)) {
			return false, fmt.Errorf("outbox: At is more than %s ahead",
				carlos.MaxAhead)
		}
		due = opt.at
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return false, fmt.Errorf("outbox: encode payload: %w", err)
	}
	var owner any
	if opt.owner != "" {
		owner = opt.owner
	}
	res := tx.Exec(`INSERT INTO rastrillo_outbox
		(kind, key, owner, payload, state, attempts, due_at, created_at)
		VALUES (?, ?, ?, ?, 'queued', 0, ?, ?)
		ON CONFLICT (kind, key) DO NOTHING`,
		queue.kind.Name, key, owner, string(body), due.Unix(), now.Unix())
	if res.Error != nil {
		return false, fmt.Errorf("outbox: enqueue: %w", res.Error)
	}
	return markEnqueued(tx, res.RowsAffected == 1), nil
}

// markEnqueued tells the Box.Transaction that tx runs in, if any, that
// a row was created, so it signals Changed once tx commits. It returns
// created.
func markEnqueued(tx *gorm.DB, created bool) bool {
	if ctx := tx.Statement.Context; created && ctx != nil {
		if enqueued, ok := ctx.Value(enqueuedKey{}).(*atomic.Bool); ok {
			enqueued.Store(true)
		}
	}
	return created
}
