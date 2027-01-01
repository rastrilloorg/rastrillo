package outbox

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"gorm.io/gorm"

	"amadan.net/rastrillo/rastrillo/carlos"
	"amadan.net/rastrillo/rastrillo/dialect"
	"amadan.net/rastrillo/rastrillo/internal/gormrows"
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
	row, err := queue.row(key, payload, options)
	if err != nil {
		return false, err
	}
	on := queue.box.on
	switch {
	case tx.Error != nil:
		err = tx.Error
	case on == dialect.SQLite:
		res := tx.Exec(queue.box.whole(insertRow+conflictIgnored),
			row.values(on)...)
		created, err = res.RowsAffected == 1, res.Error
	case tx.DryRun:
		// As on SQLite, where GORM sees to it.
	default:
		// Past GORM, which would log a repeated key as an error, and have
		// MySQL prepare and keep a statement for every item.
		created, err = row.insert(tx.Statement.Context,
			gormrows.Bare(tx.Statement.ConnPool), queue.box)
	}
	return queue.enqueued(created, err)
}

// EnqueueTx is Enqueue for a caller with a transaction of its own, begun
// on the Box's database by any library that works with database/sql, and
// on any pool of its own. Call [Box.Kick] after the commit, or the item
// waits for the next pass, up to a minute.
//
// Do no more in tx after an error, not even what is already under way: MySQL
// ends a transaction for some errors, and then saves what follows a
// statement at a time. [Box.Transaction] sees to that itself.
//
// On MySQL and Postgres, two transactions that enqueue the same new keys in
// different orders can stop each other, and the database then ends one. On
// MySQL, two that are SERIALIZABLE can do so with any one new key, and so,
// rarely, can any two with a key whose item has just been deleted. If
// [dialect.Retryable] says so of the error, run the whole transaction
// again; Enqueue alone is not enough.
//
// On Postgres, a pool of your own that uses pgx's simple protocol needs
// client_encoding UTF8 and standard_conforming_strings on, as they usually
// are; pgx refuses to send values otherwise.
//
// MySQL's driver can wait for ever for the end of an answer, whatever ctx
// says. Pools that Rastrillo opens do not; on one of your own, set the
// driver's readTimeout if it matters.
func (queue *Queue[T]) EnqueueTx(
	ctx context.Context, tx *sql.Tx, key string, payload T,
	options ...Option,
) (created bool, err error) {
	row, err := queue.row(key, payload, options)
	if err != nil {
		return false, err
	}
	return queue.enqueued(row.insert(ctx, tx, queue.box))
}

func (queue *Queue[T]) enqueued(created bool, err error) (bool, error) {
	if err != nil {
		return false, fmt.Errorf("outbox: enqueue: %w", err)
	}
	if created {
		queue.box.created.Add(1)
	}
	return created, nil
}

// row checks an item and makes the row it is stored as.
func (queue *Queue[T]) row(
	key string, payload T, options []Option,
) (queued, error) {
	var opt enqueueOptions
	for _, apply := range options {
		apply(&opt)
	}
	switch {
	case key == "":
		return queued{}, errors.New("outbox: empty key")
	case len(key) > maxKey:
		return queued{}, fmt.Errorf("outbox: key is %d bytes, over %d",
			len(key), maxKey)
	}
	now := queue.box.now()
	due := now
	if !opt.at.IsZero() {
		if opt.at.After(now.Add(carlos.MaxAhead)) {
			return queued{}, fmt.Errorf("outbox: At is more than %s ahead",
				carlos.MaxAhead)
		}
		due = opt.at
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return queued{}, fmt.Errorf("outbox: encode payload: %w", err)
	}
	row := queued{kind: queue.kind.Name, key: key, owner: opt.owner,
		payload: string(body), due: due.Unix(), now: now.Unix()}
	return row, row.storable(queue.box.on)
}
