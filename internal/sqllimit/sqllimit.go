// Package sqllimit counts requests against budgets kept in a SQL table,
// so a restart or a second process shares them. signin counts its
// misses with it and ratelimit an app's requests, each in a table of its
// own with the columns bucket, at and attempt.
package sqllimit

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"amadan.net/rastrillo/rastrillo/dialect"
	"amadan.net/rastrillo/rastrillo/internal/wholetx"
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
// the table, never input, since it is written into the SQL. MySQL and
// Postgres have the table under the name dialect's Table gives it.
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

// errSpent has Reserve's transaction undone, since it wrote nothing: a
// refusal must not depend on a commit.
var errSpent = errors.New("spent")

func stamp(at time.Time) string { return at.UTC().Format(stampLayout) }

// Reserve counts the request against every bucket, while no other request
// that names one of them is counted, so requests racing in parallel each
// see the others and only the budget's worth get through. paused true
// means a bucket was spent and nothing was written.
func (table Table) Reserve(
	ctx context.Context, now time.Time, buckets []Bucket,
) (held Reservation, paused bool, err error) {
	on, err := dialect.Of(table.DB)
	if err != nil {
		return "", false, err
	}
	stored, names := buckets, []string{}
	if on != dialect.SQLite {
		stored, names = table.stored(buckets)
		// Who has spent a budget can go on asking. They get their answer
		// without the locks, or those waiting could take all the pool's
		// connections.
		paused, err := table.spent(ctx, table.DB, on, now, stored)
		if paused || err != nil {
			return "", paused, err
		}
	}
	count := func(tx dialect.Tx) error {
		held = ""
		spent, err := table.spent(ctx, tx, on, now, stored)
		if spent {
			return errSpent
		}
		if err == nil {
			held, err = table.hold(ctx, tx, on, now, stored)
		}
		return err
	}
	err = table.whole(ctx, on, names, count)
	if err == errSpent {
		return "", true, nil
	}
	if err != nil {
		return "", false, err
	}
	return held, false, nil
}

// whole runs count in a transaction that no other with one of names runs
// beside.
func (table Table) whole(
	ctx context.Context, on dialect.Dialect, names []string,
	count func(tx dialect.Tx) error,
) error {
	if on == dialect.SQLite {
		// Not dialect.Exclusive: a request that is cancelled during the
		// COMMIT is an error, as it was before there were other databases.
		// Whoever made it has gone, and is not let through.
		return wholetx.Immediate(ctx, ctx, table.DB,
			func(conn *sql.Conn) error { return count(conn) })
	}
	return dialect.Exclusive(ctx, table.DB, names, count)
}

// stored is buckets as a server has them, and the names of their locks.
func (table Table) stored(
	buckets []Bucket,
) (stored []Bucket, names []string) {
	for _, each := range buckets {
		key := storedKey(each.Key)
		stored = append(stored, Bucket{key, each.Limit})
		names = append(names, table.Name+"/"+key)
	}
	return stored, names
}

// longestKey is how many characters a key may have on MySQL, which needs
// a limit to index it. Postgres has the same one, so that an app counts
// alike on both.
const longestKey = 400

// storedKey is what a key is stored as. A visitor can choose part of one,
// so a key that is too long, or not text the servers would store, is kept
// as its hash. So is one that looks like a hash, or it could be written to
// share another's count. SQLite stores anything.
func storedKey(key string) string {
	const hashed = "sha256:"
	if utf8.ValidString(key) &&
		!strings.ContainsRune(key, 0) && !strings.HasPrefix(key, hashed) &&
		utf8.RuneCountInString(key) <= longestKey {
		return key
	}
	return fmt.Sprintf("%s%x", hashed, sha256.Sum256([]byte(key)))
}

func (table Table) spent(
	ctx context.Context, tx dialect.Tx, on dialect.Dialect, now time.Time,
	buckets []Bucket,
) (bool, error) {
	since := stamp(now.Add(-table.Window))
	query := on.Bind(`SELECT COUNT(*) FROM ` + on.Table(table.Name) + `
		WHERE bucket = ? AND at > ?`)
	for _, each := range buckets {
		var count int
		err := tx.QueryRowContext(ctx, query, each.Key, since).Scan(&count)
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
	ctx context.Context, tx dialect.Tx, on dialect.Dialect, now time.Time,
	buckets []Bucket,
) (Reservation, error) {
	held := Reservation(rand.Text())
	insert := `INSERT INTO ` + on.Table(table.Name) + ` (bucket, at, attempt)
		VALUES (?, ?, ?)`
	args := []any{stamp(now), string(held)}
	if table.Expires {
		insert = `INSERT INTO ` + on.Table(table.Name) +
			` (bucket, at, attempt, expires) VALUES (?, ?, ?, ?)`
		args = append(args, stamp(now.Add(table.Window)))
	}
	insert = on.Bind(insert)
	for _, each := range buckets {
		result, err := tx.ExecContext(ctx, insert,
			append([]any{each.Key}, args...)...)
		if err != nil {
			return "", err
		}
		if on == dialect.SQLite {
			continue // An app's own driver may not count.
		}
		if rows, err := result.RowsAffected(); err != nil || rows != 1 {
			return "", errors.Join(err, fmt.Errorf("counting an attempt "+
				"wrote %d rows; is there a trigger on the table?", rows))
		}
	}
	return held, nil
}

// Release deletes what a reservation wrote, for a caller that counts
// only failures.
func (table Table) Release(ctx context.Context, held Reservation) error {
	_, err := table.clear(ctx, `attempt = ?`, string(held))
	return err
}

// Sweep deletes rows from before the window: they no longer count, so
// keeping them only grows the table. With Expires, it deletes rows whose
// own window has ended, and by Window only rows from before the column.
func (table Table) Sweep(ctx context.Context, now time.Time) error {
	on, err := dialect.Of(table.DB)
	if err != nil {
		return err
	}
	since := stamp(now.Add(-table.Window))
	if !table.Expires {
		return table.sweep(ctx, on, `at < ?`, since)
	}
	if on == dialect.SQLite {
		return table.sweep(ctx, on,
			`expires <= ? OR expires IS NULL AND at < ?`, stamp(now), since)
	}
	// One at a time, since each can then use the index.
	return errors.Join(table.sweep(ctx, on, `expires <= ?`, stamp(now)),
		table.sweep(ctx, on, `expires IS NULL AND at < ?`, since))
}

// perPart is how many rows a sweep deletes at a time on a server, so that
// requests do not wait behind a backlog.
const perPart = 500

func (table Table) sweep(
	ctx context.Context, on dialect.Dialect, where string, values ...any,
) error {
	part := where + fmt.Sprintf(` LIMIT %d`, perPart)
	switch on {
	case dialect.SQLite:
		_, err := table.clear(ctx, where, values...)
		return err
	case dialect.Postgres: // whose DELETE has no LIMIT
		part = `id IN (SELECT id FROM ` + on.Table(table.Name) +
			` WHERE ` + part + `)`
	}
	for {
		deleted, err := table.clear(ctx, part, values...)
		if err != nil || deleted < perPart {
			return err
		}
	}
}

// clear deletes the rows where says, and is how many those were. On a server
// it takes turns with other deletes, and runs again if a request being
// counted got in its way.
func (table Table) clear(
	ctx context.Context, where string, values ...any,
) (deleted int64, err error) {
	on, err := dialect.Of(table.DB)
	if err != nil {
		return 0, err
	}
	query := on.Bind(`DELETE FROM ` + on.Table(table.Name) + ` WHERE ` + where)
	if on == dialect.SQLite {
		_, err := table.DB.ExecContext(ctx, query, values...)
		return 0, err
	}
	err = dialect.Exclusive(ctx, table.DB, []string{table.Name},
		func(tx dialect.Tx) error {
			result, err := tx.ExecContext(ctx, query, values...)
			if err == nil {
				deleted, err = result.RowsAffected()
			}
			return err
		})
	return deleted, err
}
