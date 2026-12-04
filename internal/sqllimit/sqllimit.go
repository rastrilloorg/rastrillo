// Package sqllimit counts requests against budgets kept in a SQL table,
// so a restart or a second process shares them. signin counts its
// misses with it and ratelimit an app's requests, each in a table of its
// own with the columns bucket, at and attempt.
package sqllimit

import (
	"context"
	"crypto/rand"
	"database/sql"
	"database/sql/driver"
	"time"
)

// stampLayout is fixed width, so the text comparisons in SQL order the
// times as times.
const stampLayout = "2006-01-02T15:04:05.000000000Z"

// Bucket is one budget a request counts against: at most Limit rows
// under Key within the window.
type Bucket struct {
	Key   string
	Limit int
}

// Table is a budget table. Name is a constant of the package that owns
// the table, never input, since it is written into the SQL.
//
// Expires says the table has an expires column, for a table that
// limiters of different windows share: each row then records when its
// own window ends, and Sweep deletes by that rather than by Window.
type Table struct {
	DB      *sql.DB
	Name    string
	Window  time.Duration
	Expires bool
}

// Reservation names the rows one request wrote. A random token, not a
// rowid: SQLite hands a swept row's rowid to the next insert, and a
// late release would then delete a newer request's rows.
type Reservation string

func stamp(at time.Time) string { return at.UTC().Format(stampLayout) }

// Reserve counts the request against every bucket, in one immediate
// transaction, so requests racing in parallel each see the others and
// only the budget's worth get through. paused true means a bucket was
// spent and nothing was written.
func (table Table) Reserve(
	ctx context.Context, now time.Time, buckets []Bucket,
) (held Reservation, paused bool, err error) {
	conn, err := table.DB.Conn(ctx)
	if err != nil {
		return "", false, err
	}
	defer conn.Close()
	if _, err := conn.ExecContext(ctx, "BEGIN IMMEDIATE"); err != nil {
		return "", false, err
	}
	committed := false
	defer func() {
		if !committed {
			rollBack(ctx, conn)
		}
	}()
	paused, err = table.spent(ctx, conn, now, buckets)
	if err != nil || paused {
		return "", paused, err
	}
	held, err = table.hold(ctx, conn, now, buckets)
	if err != nil {
		return "", false, err
	}
	if _, err := conn.ExecContext(ctx, "COMMIT"); err != nil {
		return "", false, err
	}
	committed = true
	return held, false, nil
}

// rollBack ends a transaction Reserve did not commit. A connection that
// cannot roll back is evicted, because back in the pool it would hold
// the write lock for whoever came next.
func rollBack(ctx context.Context, conn *sql.Conn) {
	_, err := conn.ExecContext(context.WithoutCancel(ctx), "ROLLBACK")
	if err != nil {
		conn.Raw(func(any) error { return driver.ErrBadConn })
	}
}

func (table Table) spent(
	ctx context.Context, conn *sql.Conn, now time.Time, buckets []Bucket,
) (bool, error) {
	since := stamp(now.Add(-table.Window))
	for _, each := range buckets {
		var count int
		err := conn.QueryRowContext(ctx,
			`SELECT COUNT(*) FROM `+table.Name+`
			 WHERE bucket = ? AND at > ?`, each.Key, since).Scan(&count)
		if err != nil {
			return false, err
		}
		if count >= each.Limit {
			return true, nil
		}
	}
	return false, nil
}

func (table Table) hold(
	ctx context.Context, conn *sql.Conn, now time.Time, buckets []Bucket,
) (Reservation, error) {
	held := Reservation(rand.Text())
	insert := `INSERT INTO ` + table.Name + ` (bucket, at, attempt)
		VALUES (?, ?, ?)`
	args := []any{stamp(now), string(held)}
	if table.Expires {
		insert = `INSERT INTO ` + table.Name +
			` (bucket, at, attempt, expires) VALUES (?, ?, ?, ?)`
		args = append(args, stamp(now.Add(table.Window)))
	}
	for _, each := range buckets {
		_, err := conn.ExecContext(ctx, insert,
			append([]any{each.Key}, args...)...)
		if err != nil {
			return "", err
		}
	}
	return held, nil
}

// Release deletes what a reservation wrote, for a caller that counts
// only failures.
func (table Table) Release(ctx context.Context, held Reservation) error {
	_, err := table.DB.ExecContext(ctx,
		`DELETE FROM `+table.Name+` WHERE attempt = ?`, string(held))
	return err
}

// Sweep deletes rows from before the window: they no longer count, so
// keeping them only grows the table. With Expires, it deletes rows whose
// own window has ended, and by Window only rows from before the column.
func (table Table) Sweep(ctx context.Context, now time.Time) error {
	since := stamp(now.Add(-table.Window))
	if !table.Expires {
		_, err := table.DB.ExecContext(ctx,
			`DELETE FROM `+table.Name+` WHERE at < ?`, since)
		return err
	}
	_, err := table.DB.ExecContext(ctx,
		`DELETE FROM `+table.Name+` WHERE expires <= ?
		 OR expires IS NULL AND at < ?`, stamp(now), since)
	return err
}
