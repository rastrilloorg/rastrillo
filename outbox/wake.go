package outbox

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"time"
)

// sweepEvery is the safety pass's interval while the instance is awake,
// for commits that enqueued without a kick.
const sweepEvery = time.Minute

// Start settles sends whose lease expired, then starts a pass on
// Config.Background and returns without waiting for it, so sending the
// backlog does not delay the app's start. That pass delivers what came
// due while the app was down or asleep. From then
// on, passes run on the group: after each kick, when the next row can
// be sent, and every minute, which also deletes old finished rows. ctx
// ends them, as stopping the group does, and Stop waits for the pass in
// progress, the boot pass too. On a group already stopped, Start runs
// nothing and returns an error.
func (box *Box) Start(ctx context.Context) error {
	if box.group == nil {
		return errors.New("outbox: Start needs Config.Background, the " +
			"group that stops the drain before the database closes")
	}
	if box.stopping() {
		return errStartStopped
	}
	box.mu.Lock()
	if box.started != nil {
		box.mu.Unlock()
		return errors.New("outbox: Start called twice on one Box")
	}
	box.started = ctx
	box.running = true
	box.mu.Unlock()
	err := box.recoverLeases(ctx)
	if err == nil && !box.group.Go(box.passes) {
		err = errStartStopped
	}
	if err != nil {
		box.mu.Lock()
		box.started, box.running = nil, false
		box.mu.Unlock()
		return err
	}
	box.group.Loop(ctx, sweepEvery, box.sweep)
	return nil
}

var errStartStopped = errors.New("outbox: Start after " +
	"Config.Background stopped; start the box before stopping the group")

// Kick asks for a pass soon and returns at once. A kick during a pass
// runs one more after it; a kick before Start is left to its boot pass.
func (box *Box) Kick() {
	box.mu.Lock()
	defer box.mu.Unlock()
	switch {
	case box.started == nil:
	case box.running:
		box.kicked = true
	default:
		// A stopped group starts nothing, and must not look busy.
		box.running = box.group.Go(box.passes)
	}
}

// NextDue is when this Box next has work: the earliest time a queued
// row can be sent, which for a paused kind is no sooner than the end of
// its pause, or the lease end of a row being sent, counting only
// registered kinds. It is zero when there is none, and
// may be in the past when work is due now. If the table cannot be read
// it logs and returns the current time, erring towards waking.
func (box *Box) NextDue() time.Time {
	now := box.now()
	next, err := box.earliest(context.Background(), now, math.MinInt64)
	if err != nil {
		box.logger.Error("outbox: read next due time", "err", err)
		return now
	}
	return next
}

// Changed receives when [Box.NextDue] may have moved, so a caller can
// tell the platform when to wake the instance: after a commit through
// Transaction that enqueued, after each claim, and after a pass or an
// operation that moved it. It holds at most one signal, and nothing
// waits for it to be read.
func (box *Box) Changed() <-chan struct{} { return box.changed }

// passes runs passes until one ends without a kick having come in.
func (box *Box) passes() {
	box.mu.Lock()
	ctx := box.started
	box.mu.Unlock()
	for {
		box.pass(ctx)
		box.mu.Lock()
		if !box.kicked || box.stopping() {
			box.running = false
			box.mu.Unlock()
			return
		}
		box.kicked = false
		box.mu.Unlock()
	}
}

// pass drains, then signals Changed and re-arms the timer.
func (box *Box) pass(ctx context.Context) {
	if err := box.Drain(ctx); err != nil && ctx.Err() == nil {
		box.logger.Error("outbox: drain pass", "err", err)
	}
	now := box.now()
	next, err := box.earliest(ctx, now, math.MinInt64)
	if err == nil {
		box.signal(next)
		// Only future times arm the timer: a row left due now, such as
		// one sent this pass and queued again at once, waits for the
		// next pass rather than sending in a loop.
		next, err = box.earliest(ctx, now, now.Unix())
	}
	if err != nil {
		if ctx.Err() == nil {
			box.logger.Error("outbox: read next due time", "err", err)
		}
		return
	}
	box.arm(next, now)
}

func (box *Box) signal(next time.Time) {
	box.mu.Lock()
	moved := box.stale || !next.Equal(box.lastDue)
	box.lastDue, box.stale = next, false
	box.mu.Unlock()
	if moved {
		box.poke()
	}
}

// notify signals Changed without reading NextDue, for a commit or a
// claim that moved it. The reader may then hold a time lastDue does not
// know, so the next signal fires whatever it reads.
func (box *Box) notify() {
	box.mu.Lock()
	box.stale = true
	box.mu.Unlock()
	box.poke()
}

func (box *Box) poke() {
	select {
	case box.changed <- struct{}{}:
	default:
	}
}

func (box *Box) arm(next, now time.Time) {
	box.mu.Lock()
	defer box.mu.Unlock()
	box.timer.Stop()
	box.timer = nil
	if !next.IsZero() && box.group != nil {
		box.timer = box.group.After(next.Sub(now), box.Kick)
	}
}

// sweep is the minute pass.
func (box *Box) sweep() {
	box.mu.Lock()
	ctx := box.started
	box.mu.Unlock()
	if _, err := box.deleteFinished(ctx); err != nil && ctx.Err() == nil {
		box.logger.Error("outbox: delete finished rows", "err", err)
	}
	box.Kick()
}

// stopping reports whether the group has stopped, so a pass claims
// nothing more while shutdown waits for it.
func (box *Box) stopping() bool {
	if box.group == nil {
		return false
	}
	select {
	case <-box.group.Done():
		return true
	default:
		return false
	}
}

// queuedSQL answers, per kind, its earliest queued row and its earliest
// queued row after the floor; leaseSQL the earliest lease after it.
const (
	queuedSQL = `SELECT kind, min(due_at),
		min(CASE WHEN due_at > ? THEN due_at END)
	FROM rastrillo_outbox
	WHERE state = 'queued' AND kind IN (SELECT value FROM json_each(?))
	GROUP BY kind`
	leaseSQL = `SELECT min(lease_until) FROM rastrillo_outbox
	WHERE state = 'sending' AND lease_until > ?
		AND kind IN (SELECT value FROM json_each(?))`
)

// earliest is NextDue counting only times after floor, in Unix seconds.
// A paused kind's queued rows count from the end of its pause, the
// soonest they can be claimed; a pause with nothing queued counts not
// at all, so the platform is never woken for it.
func (box *Box) earliest(
	ctx context.Context, now time.Time, floor int64,
) (time.Time, error) {
	box.mu.Lock()
	names := []string{}
	paused := map[string]int64{}
	for name := range box.kinds {
		names = append(names, name)
		if end := box.paused[name]; end.After(now) {
			// Rounded up: a wake before the pause ends finds the kind
			// still paused and re-arms no timer.
			paused[name] = end.Add(time.Second - 1).Unix()
		}
	}
	box.mu.Unlock()
	kinds, err := json.Marshal(names)
	if err != nil {
		return time.Time{}, err
	}
	next, err := box.earliestQueued(ctx, string(kinds), paused, floor)
	if err != nil {
		return time.Time{}, err
	}
	var lease sql.NullInt64
	err = box.database.Reader().QueryRowContext(ctx, leaseSQL, floor,
		string(kinds)).Scan(&lease)
	if err != nil {
		return time.Time{}, fmt.Errorf("outbox: next due: %w", err)
	}
	if lease.Valid {
		next = earlier(next, time.Unix(lease.Int64, 0))
	}
	return next, nil
}

func (box *Box) earliestQueued(
	ctx context.Context, kinds string, paused map[string]int64, floor int64,
) (time.Time, error) {
	rows, err := box.database.Reader().QueryContext(ctx, queuedSQL, floor,
		kinds)
	if err != nil {
		return time.Time{}, fmt.Errorf("outbox: next due: %w", err)
	}
	defer rows.Close()
	var next time.Time
	for rows.Next() {
		var kind string
		var first int64
		var afterFloor sql.NullInt64
		if err := rows.Scan(&kind, &first, &afterFloor); err != nil {
			return time.Time{}, fmt.Errorf("outbox: next due: %w", err)
		}
		// A pause past the floor holds back even the rows due before
		// it; otherwise only rows due after the floor count.
		at, counted := afterFloor.Int64, afterFloor.Valid
		if end, ok := paused[kind]; ok && end > floor {
			at, counted = max(first, end), true
		}
		if counted {
			next = earlier(next, time.Unix(at, 0))
		}
	}
	if err := rows.Err(); err != nil {
		return time.Time{}, fmt.Errorf("outbox: next due: %w", err)
	}
	return next, nil
}

// earlier treats zero as no time at all.
func earlier(one, two time.Time) time.Time {
	if one.IsZero() || two.Before(one) {
		return two
	}
	return one
}
