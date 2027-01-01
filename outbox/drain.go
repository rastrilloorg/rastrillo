package outbox

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"runtime/debug"
	"time"
	"unicode/utf8"

	"amadan.net/rastrillo/rastrillo/dialect"
)

const (
	// leaseMargin is added to a kind's Timeout, so a lease outlives the
	// Send it covers.
	leaseMargin = 30 * time.Second
	maxNote     = 1000
)

var errLeaseExpired = errors.New("outcome unknown: lease expired")

// handler is a registered Kind without its payload type, so a pass can
// dispatch rows by kind name.
type handler struct {
	name        string
	uncertain   Policy
	backoff     []time.Duration
	maxAttempts int
	timeout     time.Duration
	deliver     func(context.Context, claim) error
}

// claim is a row leased by this process, read in full before its send.
type claim struct {
	id             int64
	kind, key      string
	owner, payload string
	attempts       int
	// manual marks a retry a person asked for, which recovery holds.
	manual bool
	// The rest is what the row had before it was claimed, on a server.
	state    string
	due      int64
	note     sql.NullString
	finished sql.NullInt64
}

// The attempts match is the fence: a row recovered and claimed again
// since this process claimed it has a higher count.
const settleSQL = `UPDATE rastrillo_outbox
	SET state = ?, due_at = coalesce(?, due_at),
		last_error = coalesce(?, last_error), finished_at = ?,
		lease_until = NULL
	WHERE id = ? AND state = 'sending' AND attempts = ?`

// One row per claim, so a row is leased only while it is being sent: a
// batch would leave rows waiting behind slow sends with leases running
// out. The first JSON object maps each claimable kind to its lease in
// seconds; the array holds ids this pass queued again, so a row due
// again at once is not sent twice in one pass.
const claimSQL = `UPDATE rastrillo_outbox
	SET state = 'sending', attempts = attempts + 1, manual = 0,
		lease_until = ? + (SELECT value FROM json_each(?)
			WHERE json_each.key = rastrillo_outbox.kind)
	WHERE id = (SELECT id FROM rastrillo_outbox
		WHERE state = 'queued' AND due_at <= ?
			AND kind IN (SELECT key FROM json_each(?))
			AND id NOT IN (SELECT value FROM json_each(?))
		ORDER BY due_at, id LIMIT 1)
	RETURNING id, kind, key, coalesce(owner, ''), payload, attempts`

// Drain runs one pass: it recovers sends whose lease expired, then
// claims and sends the due rows of the kinds registered on box, oldest
// first, one at a time, until none is left. A lease keeps concurrent
// passes, in this process or another on the same database, from
// claiming one row at once; a send that outlasts its lease can overlap.
func (box *Box) Drain(ctx context.Context) error {
	// Stopping the group ends all but a send, which it waits for.
	work, cancel := box.untilStopped(ctx)
	defer cancel()
	stopped := func(err error) error {
		if endedByStop(ctx, work, err) {
			return nil // as when it stops between two sends
		}
		return err
	}
	if err := box.recoverLeases(work); err != nil {
		return stopped(err)
	}
	if err := box.reportUnknown(work); err != nil {
		return stopped(err)
	}
	requeued := []int64{}
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		if box.stopping() {
			return nil
		}
		row, found, err := box.claim(work, requeued)
		if err != nil || !found {
			return stopped(err)
		}
		state, _, err := box.send(ctx, row, (*handler).settle)
		if err != nil {
			return err
		}
		if state == "queued" {
			requeued = append(requeued, row.id)
		}
	}
}

func (box *Box) claim(
	ctx context.Context, requeued []int64,
) (claim, bool, error) {
	if box.on != dialect.SQLite {
		return box.claimDue(ctx, requeued)
	}
	writer, now, err := box.writerNow(ctx)
	if err != nil {
		return claim{}, false, fmt.Errorf("outbox: claim: %w", err)
	}
	defer writer.Close()
	leases := box.leases(now)
	if len(leases) == 0 {
		return claim{}, false, nil
	}
	kinds, err := json.Marshal(leases)
	if err != nil {
		return claim{}, false, err
	}
	skipped, err := json.Marshal(requeued)
	if err != nil {
		return claim{}, false, err
	}
	var row claim
	// Not cancellable: once the UPDATE commits, abandoning the RETURNING
	// row would leave it leased and later held as if sent.
	err = writer.QueryRowContext(context.WithoutCancel(ctx), claimSQL,
		now.Unix(), string(kinds), now.Unix(), string(kinds),
		string(skipped)).Scan(&row.id, &row.kind, &row.key, &row.owner,
		&row.payload, &row.attempts)
	return box.claimed(row, err)
}

// writerNow waits for the one writer connection and only then reads the
// clock, so a lease counted from that time is not spent waiting behind
// an app's transaction. Close the connection when done.
func (box *Box) writerNow(ctx context.Context) (*sql.Conn, time.Time, error) {
	writer, err := box.database.Writer().Conn(ctx)
	if err != nil {
		return nil, time.Time{}, err
	}
	return writer, box.now(), nil
}

// claimed notes a row a claim scanned into row as being sent by this
// process; err is the claim's, sql.ErrNoRows when it found none.
func (box *Box) claimed(row claim, err error) (claim, bool, error) {
	if errors.Is(err, sql.ErrNoRows) {
		return claim{}, false, nil
	}
	if err != nil {
		return claim{}, false, fmt.Errorf("outbox: claim: %w", err)
	}
	box.mu.Lock()
	box.sending[row.id] = true
	box.mu.Unlock()
	// The lease is the platform's wake if this process dies mid-send.
	box.notify()
	return row, true, nil
}

// leases maps each registered kind not under a pause to its lease, in
// seconds.
func (box *Box) leases(now time.Time) map[string]int64 {
	box.mu.Lock()
	defer box.mu.Unlock()
	leases := map[string]int64{}
	for name, kind := range box.kinds {
		if now.Before(box.paused[name]) {
			continue
		}
		leases[name] = seconds(kind.timeout + leaseMargin)
	}
	return leases
}

// send delivers one claimed row, records the result as settle maps it
// and returns the row's new state. recorded is false when another
// drainer settled the row first, after its lease ran out; the state is
// then only what this send would have written.
func (box *Box) send(
	ctx context.Context, row claim,
	settle func(*handler, error, int, time.Time) settlement,
) (string, bool, error) {
	defer box.forget(row.id)
	box.mu.Lock()
	kind := box.kinds[row.kind]
	box.mu.Unlock()
	err := box.call(ctx, kind, row)
	now := box.now()
	settled := settle(kind, err, row.attempts, now)
	if settled.pause > 0 {
		box.mu.Lock()
		box.paused[kind.name] = later(box.paused[kind.name],
			now.Add(settled.pause))
		box.mu.Unlock()
	}
	written, err := box.write(ctx, settleSQL, settled, row)
	if err == nil && written == 0 {
		box.logger.Warn("outbox: result not recorded; another drainer "+
			"took the row after its lease expired",
			"kind", kind.name, "id", row.id, "result", settled.state)
	}
	return settled.state, written == 1, err
}

func (box *Box) call(
	ctx context.Context, kind *handler, row claim,
) (err error) {
	ctx, cancel := context.WithTimeout(ctx, kind.timeout)
	defer cancel()
	defer func() {
		if recovered := recover(); recovered != nil {
			box.logger.Error("outbox: Send panicked", "kind", kind.name,
				"id", row.id, "panic", recovered,
				"stack", string(debug.Stack()))
			err = Uncertain(fmt.Errorf("%s: Send panicked: %v",
				kind.name, recovered))
		}
	}()
	return kind.deliver(ctx, row)
}

func (queue *Queue[T]) deliver(ctx context.Context, row claim) error {
	var payload T
	if err := json.Unmarshal([]byte(row.payload), &payload); err != nil {
		return Permanent(fmt.Errorf("%s: payload does not decode: %w",
			queue.kind.Name, err))
	}
	return queue.kind.Send(ctx, Item[T]{ID: row.id, Key: row.key,
		Owner: row.owner, Attempt: row.attempts, Payload: payload})
}

// write applies settled to row with query, which is settleSQL with
// optional extra conditions whose values follow in fence, and reports how
// many rows changed.
func (box *Box) write(
	ctx context.Context, query string, settled settlement, row claim,
	fence ...any,
) (int64, error) {
	var due, finished, note any
	if settled.due != 0 {
		due = settled.due
	}
	if settled.finished != 0 {
		finished = settled.finished
	}
	if settled.state != "sent" {
		note = truncate(settled.note)
		if box.on != dialect.SQLite {
			note = truncate(asText(settled.note))
		}
	}
	args := append([]any{settled.state, due, note, finished, row.id,
		row.attempts}, fence...)
	// A result is recorded even when ctx ends: the send already happened.
	ctx, cancel := box.outlive(ctx)
	defer cancel()
	written, err := box.change(ctx, query, args...)
	if err != nil && box.on != dialect.SQLite {
		return 0, unsettled{fmt.Errorf("outbox: record %s item %d as %s: %w",
			row.kind, row.id, settled.state, err)}
	}
	if err != nil {
		return 0, fmt.Errorf("outbox: record %s: %w", settled.state, err)
	}
	return written, nil
}

// unsettled is why nobody knows what became of an item. A pass logs it even
// if it was told to stop, since the item will be held or sent again.
type unsettled struct{ error }

func (why unsettled) Unwrap() error { return why.error }

func (box *Box) forget(id int64) {
	box.mu.Lock()
	defer box.mu.Unlock()
	delete(box.sending, id)
}

func later(one, two time.Time) time.Time {
	if one.After(two) {
		return one
	}
	return two
}

// seconds rounds up, so a lease is never shorter than asked.
func seconds(span time.Duration) int64 {
	return int64((span + time.Second - 1) / time.Second)
}

func truncate(note string) string {
	if len(note) <= maxNote {
		return note
	}
	cut := maxNote
	for cut > 0 && !utf8.RuneStart(note[cut]) {
		cut--
	}
	return note[:cut]
}
