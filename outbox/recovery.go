package outbox

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"time"
)

// recoverLeases settles rows whose lease expired as unknown outcomes,
// except rows this process is still sending: a Send that overran its
// lease is still running, and only it knows how it ended. A retry a
// person asked for is settled as that retry would have been, so it is
// held rather than handed to the kind's automatic retries. So is a row
// of a kind this process has no handler for, such as one a new version
// removed: nothing here can send it, and a person can then cancel it.
func (box *Box) recoverLeases(ctx context.Context) error {
	now := box.now()
	rows, err := box.database.Reader().QueryContext(ctx, `SELECT id, kind,
		attempts, manual FROM rastrillo_outbox
		WHERE state = 'sending' AND lease_until <= ?`, now.Unix())
	if err != nil {
		return fmt.Errorf("outbox: find expired leases: %w", err)
	}
	expired, err := scanExpired(rows)
	if err != nil {
		return fmt.Errorf("outbox: find expired leases: %w", err)
	}
	for _, row := range expired {
		box.mu.Lock()
		kind, sending := box.kinds[row.kind], box.sending[row.id]
		box.mu.Unlock()
		if sending {
			continue
		}
		settled := recovered(kind, row, now)
		// The lease is checked again because another drainer may have
		// renewed it since the read.
		written, err := box.write(ctx, settleSQL+` AND lease_until <= ?`,
			settled, row.id, row.attempts, now.Unix())
		if err != nil {
			return err
		}
		if written == 1 {
			box.logger.Warn("outbox: recovered an expired lease",
				"kind", row.kind, "id", row.id, "state", settled.state)
		}
	}
	return nil
}

func recovered(kind *handler, row claim, now time.Time) settlement {
	if kind == nil {
		return settlement{state: "held", finished: now.Unix(),
			note: fmt.Sprintf("%s; kind %q has no handler here",
				errLeaseExpired, row.kind)}
	}
	if row.manual {
		return kind.settleOnce(Uncertain(errLeaseExpired), row.attempts, now)
	}
	return kind.settle(Uncertain(errLeaseExpired), row.attempts, now)
}

func scanExpired(rows *sql.Rows) ([]claim, error) {
	defer rows.Close()
	var expired []claim
	for rows.Next() {
		var row claim
		err := rows.Scan(&row.id, &row.kind, &row.attempts, &row.manual)
		if err != nil {
			return nil, err
		}
		expired = append(expired, row)
	}
	return expired, rows.Err()
}

// reportUnknown logs, once per process for each name, queued rows of a
// kind this process did not register. They stay queued for a version
// that registers the kind, or for a person.
func (box *Box) reportUnknown(ctx context.Context) error {
	box.mu.Lock()
	known := []string{}
	for name := range box.kinds {
		known = append(known, name)
	}
	for name := range box.reported {
		known = append(known, name)
	}
	box.mu.Unlock()
	names, err := json.Marshal(known)
	if err != nil {
		return err
	}
	rows, err := box.database.Reader().QueryContext(ctx, `SELECT DISTINCT
		kind FROM rastrillo_outbox WHERE state = 'queued'
		AND kind NOT IN (SELECT value FROM json_each(?))`, string(names))
	if err != nil {
		return fmt.Errorf("outbox: find unregistered kinds: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return fmt.Errorf("outbox: find unregistered kinds: %w", err)
		}
		box.mu.Lock()
		first := !box.reported[name]
		box.reported[name] = true
		box.mu.Unlock()
		if first {
			box.logger.Warn("outbox: queued rows have a kind this "+
				"process did not register; they wait for a version "+
				"that does, or for a person", "kind", name)
		}
	}
	return rows.Err()
}
