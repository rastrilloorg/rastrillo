package outbox

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math"
	"time"

	rastrillo "amadan.net/rastrillo/rastrillo"
	"amadan.net/rastrillo/rastrillo/dialect"
	"amadan.net/rastrillo/rastrillo/op"
)

const (
	msgNilAuthorize = "outbox: Operations needs an authorize func; the " +
		"outbox holds every user's personal data, so there is no safe " +
		"default"
	msgNotRetryable   = "only held or failed items can be retried"
	msgNotCancellable = "items being sent or already sent cannot be " +
		"cancelled"
	msgNoSender = "this app has no sender for this item's kind"
)

// raceTries bounds how often retry and cancel read a row again after
// another drainer moved it between their read and their write.
const raceTries = 3

// Entry is one item as outbox.list answers it. The payload is left out:
// it can hold anyone's personal data, and acting on an item never needs
// it.
type Entry struct {
	ID       int64  `json:"id"`
	Kind     string `json:"kind"`
	Key      string `json:"key"`
	Owner    string `json:"owner"`
	State    string `json:"state"`
	Attempts int    `json:"attempts"`
	// DueAt is when the item is next sent, while it is queued.
	DueAt     time.Time `json:"due_at"`
	LastError string    `json:"last_error"`
	CreatedAt time.Time `json:"created_at"`
	// FinishedAt is nil until the item is sent, failed, held or
	// cancelled.
	FinishedAt *time.Time `json:"finished_at"`
	// Handled is false for a kind this process did not register, which
	// it can list and cancel but not send.
	Handled bool `json:"handled"`
}

// Page is one page of outbox.list. NextAfter is null on the last page.
type Page struct {
	Items     []Entry `json:"items"`
	NextAfter *string `json:"next_after"`
}

// Status is the state outbox.retry or outbox.cancel left an item in.
type Status struct {
	ID    int64  `json:"id"`
	State string `json:"state"`
}

type listInput struct {
	State string `json:"state,omitempty"`
	Kind  string `json:"kind,omitempty"`
	After string `json:"after,omitempty"`
}

type itemID struct {
	ID int64 `json:"id"`
}

// Operations returns outbox.list, outbox.retry and outbox.cancel for the
// app's API and MCP doors. Each calls authorize with the caller before
// anything else and returns its error as is. It panics on a nil
// authorize: the outbox holds personal data from every user, so the
// app must say who may see it.
func (box *Box) Operations(
	authorize func(context.Context, rastrillo.Actor) error,
) []op.Descriptor {
	if authorize == nil {
		panic(msgNilAuthorize)
	}
	return []op.Descriptor{
		box.listOperation(authorize),
		box.retryOperation(authorize),
		box.cancelOperation(authorize),
	}
}

func (box *Box) listOperation(
	authorize func(context.Context, rastrillo.Actor) error,
) op.Descriptor {
	return op.Define("outbox.list", op.Spec{
		Description: "List outbox items, held and failed first, then " +
			"newest first. Filter by state or kind, and pass next_after " +
			"as after for the next page. Payloads are not shown.",
		Access:  rastrillo.Read,
		InQuery: true,
	}, func(
		ctx context.Context, rc *rastrillo.Ctx, in listInput,
	) (Page, error) {
		if err := authorize(ctx, rc.Actor); err != nil {
			return Page{}, err
		}
		return box.list(ctx, in)
	}).Descriptor
}

func (box *Box) retryOperation(
	authorize func(context.Context, rastrillo.Actor) error,
) op.Descriptor {
	return op.Define("outbox.retry", op.Spec{
		Description: "Send a held or failed outbox item once more, now. " +
			"If that fails it goes back to failed or held, with no " +
			"automatic retries.",
		Confirm: "Send outbox item {id} again now? A held item may " +
			"already have been delivered.",
		Access: rastrillo.Write,
	}, func(
		ctx context.Context, rc *rastrillo.Ctx, in itemID,
	) (Status, error) {
		if err := authorize(ctx, rc.Actor); err != nil {
			return Status{}, err
		}
		return box.retry(ctx, in.ID)
	}).Descriptor
}

func (box *Box) cancelOperation(
	authorize func(context.Context, rastrillo.Actor) error,
) op.Descriptor {
	return op.Define("outbox.cancel", op.Spec{
		Description: "Cancel a queued, held or failed outbox item, so it " +
			"is never sent. Cancelling it again changes nothing.",
		Confirm:     "Cancel outbox item {id}? It will not be sent.",
		Access:      rastrillo.Write,
		Destructive: true,
		Idempotent:  true,
	}, func(
		ctx context.Context, rc *rastrillo.Ctx, in itemID,
	) (Status, error) {
		if err := authorize(ctx, rc.Actor); err != nil {
			return Status{}, err
		}
		return box.cancel(ctx, in.ID)
	}).Descriptor
}

// The state check makes this the claim: of a retry and a drain, or two
// retries, only one moves the row to sending. manual tells recovery the
// attempt was a person's single try, should this process die during it.
const retrySQL = `UPDATE rastrillo_outbox
	SET state = 'sending', attempts = attempts + 1, lease_until = ?,
		finished_at = NULL, manual = 1
	WHERE id = ? AND state IN ('held', 'failed')
	RETURNING id, kind, key, coalesce(owner, ''), payload, attempts`

func (box *Box) retry(ctx context.Context, id int64) (Status, error) {
	for range raceTries {
		kind, state, err := box.find(ctx, id)
		if err != nil {
			return Status{}, err
		}
		if state != "held" && state != "failed" {
			return Status{}, op.Conflict{Message: msgNotRetryable}
		}
		box.mu.Lock()
		sender := box.kinds[kind]
		box.mu.Unlock()
		if sender == nil {
			return Status{}, op.Conflict{Message: msgNoSender}
		}
		row, claimed, err := box.claimRetry(ctx, id, sender)
		if err != nil {
			return Status{}, err
		}
		if !claimed {
			continue
		}
		state, recorded, err := box.send(ctx, row, (*handler).settleOnce)
		box.refresh(ctx)
		if err != nil {
			return Status{}, err
		}
		if !recorded {
			// Another drainer settled the row while this Send overran
			// its lease, so the caller is told what the table holds.
			_, state, err = box.find(ctx, id)
			if err != nil {
				return Status{}, err
			}
		}
		return Status{ID: id, State: state}, nil
	}
	return Status{}, op.Conflict{Message: msgNotRetryable}
}

func (box *Box) claimRetry(
	ctx context.Context, id int64, kind *handler,
) (claim, bool, error) {
	lasts := seconds(kind.timeout + leaseMargin)
	if box.on != dialect.SQLite {
		return box.claimHeld(ctx, id, lasts)
	}
	writer, now, err := box.writerNow(ctx)
	if err != nil {
		return claim{}, false, fmt.Errorf("outbox: claim: %w", err)
	}
	defer writer.Close()
	lease := now.Unix() + lasts
	var row claim
	// Not cancellable, for the same reason as the drain's claim.
	err = writer.QueryRowContext(context.WithoutCancel(ctx), retrySQL,
		lease, id).Scan(&row.id, &row.kind, &row.key, &row.owner,
		&row.payload, &row.attempts)
	return box.claimed(row, err)
}

// settleOnce is settle for a retry a person asked for: a failure ends
// the row at once instead of starting another backoff run.
func (kind *handler) settleOnce(
	err error, attempts int, now time.Time,
) settlement {
	settled := kind.settle(err, attempts, now)
	if settled.state == "sent" || settled.state == "cancelled" {
		return settled
	}
	state := "failed"
	var out *outcome
	if errors.As(err, &out) && out.verdict == uncertain {
		state = "held"
	}
	return settlement{state: state, finished: now.Unix(),
		note: err.Error(), pause: settled.pause}
}

const cancelSQL = `UPDATE rastrillo_outbox
	SET state = 'cancelled', finished_at = ?, lease_until = NULL
	WHERE id = ? AND state IN ('queued', 'held', 'failed')`

func (box *Box) cancel(ctx context.Context, id int64) (Status, error) {
	for range raceTries {
		changed, err := box.change(ctx, cancelSQL, box.now().Unix(), id)
		if err != nil {
			return Status{}, fmt.Errorf("outbox: cancel: %w", err)
		}
		if changed == 1 {
			box.refresh(ctx)
			return Status{ID: id, State: "cancelled"}, nil
		}
		_, state, err := box.find(ctx, id)
		switch {
		case err != nil:
			return Status{}, err
		case state == "cancelled":
			return Status{ID: id, State: state}, nil
		case state == "sending" || state == "sent":
			return Status{}, op.Conflict{Message: msgNotCancellable}
		}
	}
	return Status{}, op.Conflict{Message: msgNotCancellable}
}

// find reads a row's kind and state, or refuses with op.NotFound.
func (box *Box) find(
	ctx context.Context, id int64,
) (kind, state string, err error) {
	err = box.database.Reader().QueryRowContext(ctx, box.whole(
		`SELECT kind, state FROM rastrillo_outbox WHERE id = ?`), id).
		Scan(&kind, &state)
	if errors.Is(err, sql.ErrNoRows) {
		return "", "", op.NotFound{}
	}
	if err != nil {
		return "", "", fmt.Errorf("outbox: read item %d: %w", id, err)
	}
	return kind, state, nil
}

// refresh signals Changed after an operation, outside any pass, that
// may have moved NextDue.
func (box *Box) refresh(ctx context.Context) {
	ctx, cancel := box.outlive(ctx)
	defer cancel()
	next, err := box.earliest(ctx, box.now(), math.MinInt64)
	if err != nil {
		box.logger.Error("outbox: read next due time", "err", err)
		return
	}
	box.signal(next)
}
