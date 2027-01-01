package outbox

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"time"

	"amadan.net/rastrillo/rastrillo/dialect"
)

// dueRow finds the next row to send and locks it, passing over the rows
// other drainers have locked. The %s are the kinds and the ids to leave.
const dueRow = `state = 'queued' AND due_at <= ? AND kind IN %s
	AND id NOT IN %s ORDER BY due_at, id LIMIT 1 FOR UPDATE SKIP LOCKED`

// claimDue is claim on a server.
func (box *Box) claimDue(
	ctx context.Context, requeued []int64,
) (claim, bool, error) {
	return box.lease(ctx, 0, func(tx dialect.Tx, row *claim) (int64, error) {
		now := box.now()
		leases := box.leases(now)
		args := []any{now.Unix()}
		for kind := range leases {
			args = append(args, kind)
		}
		err := box.scanClaim(ctx, tx, row, fmt.Sprintf(dueRow,
			box.on.In(len(leases)), idList(requeued)), args...)
		return leases[row.kind], err
	})
}

// claimHeld is claimRetry on a server.
func (box *Box) claimHeld(
	ctx context.Context, id, lasts int64,
) (claim, bool, error) {
	return box.lease(ctx, 1, func(tx dialect.Tx, row *claim) (int64, error) {
		err := box.scanClaim(ctx, tx, row, `id = ?
			AND state IN ('held', 'failed') FOR UPDATE`, id)
		return lasts, err
	})
}

// lease marks the row find locks as being sent, for the seconds find
// returns. MySQL cannot answer an UPDATE with the row, so the read and the
// write are two statements in one transaction on both servers.
//
// The update and the commit can both be held up, by someone changing the
// table or a trigger of the app's. So once the row is claimed, a lease that
// has lost much of its margin begins again. On a database that is slow for
// good the new one loses as much, and will do if the send has its time. A
// row that is not sent after all goes back as it was, unless someone else
// has claimed it since: once its lease ended it would count as one that may
// have been sent. That goes for a drain that is stopped as it claims, too.
func (box *Box) lease(
	ctx context.Context, manual int,
	find func(tx dialect.Tx, row *claim) (lasts int64, err error),
) (claim, bool, error) {
	var row claim
	var until, lasts int64
	marked := false
	err := dialect.Exclusive(ctx, box.database.Writer(), nil,
		func(tx dialect.Tx) (err error) {
			row, marked = claim{}, false
			if lasts, err = find(tx, &row); err != nil {
				return err
			}
			row.attempts++
			until = box.now().Unix() + lasts
			err = box.mark(ctx, tx, row, until, manual)
			marked = err == nil
			return err
		})
	if err != nil {
		// Only the context's own error says that nothing was saved.
		if marked && err != ctx.Err() {
			err = unsettled{fmt.Errorf("%s item %d may have been claimed, "+
				"and was not sent: %w", row.kind, row.id, err)}
		}
		return box.claimed(row, err)
	}
	if err := box.enough(ctx, row, until, lasts); err != nil {
		undone := box.unclaim(ctx, row)
		if undone != nil {
			undone = unsettled{fmt.Errorf("give back %s item %d, which "+
				"was not sent: %w", row.kind, row.id, undone)}
		}
		return box.claimed(row, errors.Join(err, undone))
	}
	return box.claimed(row, nil)
}

// enough sees to it that the send can begin, and that the lease leaves it
// all of its time.
func (box *Box) enough(
	ctx context.Context, row claim, until, lasts int64,
) error {
	whole := time.Duration(lasts) * time.Second
	least := whole - leaseMargin/2
	for renewed := 0; ; renewed++ {
		if err := ctx.Err(); err != nil {
			return err // the drain may have been stopped as this was saved
		}
		if time.Unix(until, 0).Sub(box.now()) >= least {
			return nil
		}
		if renewed == 4 {
			return fmt.Errorf("the database is too slow to send row %d: "+
				"saving the claim takes longer than its lease has to spare",
				row.id)
		}
		until = box.now().Unix() + lasts
		least = whole - leaseMargin + leaseMargin/6 // to save how it went
		if err := box.renew(ctx, row, until); err != nil {
			return err
		}
	}
}

// unclaim undoes a claim that sent nothing, and what another drainer made
// of it if it found the lease ended first. The match on attempts is
// settleSQL's fence. What a person has done since stays.
func (box *Box) unclaim(ctx context.Context, row claim) error {
	ctx, cancel := box.outlive(ctx)
	defer cancel()
	manual := 0
	if row.manual {
		manual = 1
	}
	_, err := box.change(ctx, `UPDATE rastrillo_outbox
		SET state = ?, attempts = ?, lease_until = NULL, due_at = ?,
			last_error = ?, finished_at = ?, [manual] = ?
		WHERE id = ? AND attempts = ?
			AND state IN ('sending', 'queued', 'held', 'failed')`,
		row.state, row.attempts-1, row.due, row.note, row.finished, manual,
		row.id, row.attempts)
	return err
}

// renew writes a lease again, unless it had ended and another pass has
// dealt with the row since.
func (box *Box) renew(ctx context.Context, row claim, until int64) error {
	still, err := box.change(ctx, `UPDATE rastrillo_outbox
		SET lease_until = ? WHERE id = ? AND state = 'sending'
			AND attempts = ?`, until, row.id, row.attempts)
	if err == nil && still != 1 {
		err = fmt.Errorf("row %d was not claimed in time, and is no longer "+
			"this pass's to send", row.id)
	}
	return err
}

func (box *Box) mark(
	ctx context.Context, tx dialect.Tx, row claim, until int64, manual int,
) error {
	claimed, err := affected(tx.ExecContext(ctx,
		box.whole(`UPDATE rastrillo_outbox
			SET state = 'sending', attempts = ?, lease_until = ?,
				finished_at = NULL, [manual] = ? WHERE id = ?`),
		row.attempts, until, manual, row.id))
	if err == nil && claimed != 1 {
		err = fmt.Errorf("the update of row %d changed %d rows; is there "+
			"a trigger on the table?", row.id, claimed)
	}
	return err
}

func (box *Box) scanClaim(
	ctx context.Context, tx dialect.Tx, row *claim, where string,
	args ...any,
) error {
	return tx.QueryRowContext(ctx, box.whole(`SELECT id, kind, [key],
		coalesce(owner, ''), payload, attempts, [manual], state,
		due_at, last_error, finished_at FROM rastrillo_outbox
		WHERE `+where), args...).Scan(&row.id, &row.kind, &row.key,
		&row.owner, &row.payload, &row.attempts, &row.manual, &row.state,
		&row.due, &row.note, &row.finished)
}

// idList is ids for the right side of NOT IN. They are written out, since
// a long pass could have more of them than a statement has placeholders.
// No row has id 0, so an empty list leaves nothing out.
func idList(ids []int64) string {
	list := []byte("(0")
	for _, id := range ids {
		list = strconv.AppendInt(append(list, ", "...), id, 10)
	}
	return string(append(list, ')'))
}
