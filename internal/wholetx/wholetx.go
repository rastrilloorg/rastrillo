// Package wholetx keeps work inside the transaction it was meant for.
package wholetx

import (
	"cmp"
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"sync/atomic"
	"time"
)

// shorter is what a test has put in the place of Patience's time.
var shorter atomic.Int64

// Patience is how long a server has to finish what may not be left half done
// once the caller's context has ended.
func Patience() time.Duration {
	return cmp.Or(time.Duration(shorter.Load()), 10*time.Second)
}

// Shorten has Patience be limit, or what it always is if that is 0. It is for
// tests, in which the work of one before may still go on.
func Shorten(limit time.Duration) { shorter.Store(int64(limit)) }

// Outlive is ctx for what must go on for a while after ctx has ended: until
// Patience has passed since then. While ctx has not ended, there is no limit.
func Outlive(
	ctx context.Context,
) (longer context.Context, cancel context.CancelFunc) {
	longer, end := context.WithCancel(context.WithoutCancel(ctx))
	stop := context.AfterFunc(ctx, func() { time.AfterFunc(Patience(), end) })
	return longer, func() {
		stop()
		end()
	}
}

// Failer is a transaction that an app is given without a way to end it.
// After Fail nothing in it is saved, whatever the app says.
type Failer interface{ Fail(why error) }

// errEnded is a transaction that is not the one that was begun.
var errEnded = errors.New("the database ended the transaction before its " +
	"work was done, or the work committed it, and nothing more was saved")

// Run runs work in a transaction on conn, and commits it unless work fails.
//
// MySQL ends a transaction for a deadlock, or for a lock that took too long
// if it is set to, and the connection goes on without one. What came next
// would be saved a statement at a time, by a goroutine that has not heard,
// say, or by one that dropped the error. So for the time of the work the
// connection saves nothing by itself, and a savepoint made at the start,
// which ends with its transaction, has to be there at the end. Postgres
// refuses all that follows an error by itself.
//
// When ctx ends before the commit, nothing is saved. When it ends during the
// commit, that goes on for Patience: stopped there, it would often be saved
// and reported as not. On MySQL db/mysqlpool sees to that.
func Run(
	ctx context.Context, conn *sql.Conn, mysql bool,
	options *sql.TxOptions, work func(tx *sql.Tx) error,
) error {
	if mysql {
		defer restore(ctx, conn)
		_, err := conn.ExecContext(ctx, `SET SESSION autocommit = 0`)
		if err != nil {
			return err
		}
	}
	life, end := context.WithCancel(context.WithoutCancel(ctx))
	defer end()
	outlive := context.AfterFunc(ctx, end)
	defer outlive()
	if mysql {
		life, work = ctx, marked(ctx, work)
	}
	tx, err := conn.BeginTx(life, options)
	if err != nil {
		return cmp.Or(ctx.Err(), err)
	}
	// Does nothing after a commit; runs when work panics too.
	defer tx.Rollback()
	if err := work(tx); err != nil {
		return dropped(ctx, err)
	}
	// The first may succeed when ctx has only just ended.
	if !outlive() || ctx.Err() != nil {
		return ctx.Err()
	}
	defer context.AfterFunc(ctx, func() { time.AfterFunc(Patience(), end) })()
	err = tx.Commit()
	if err != nil && ctx.Err() != nil {
		// Not the context's own error, which says that nothing was saved.
		return fmt.Errorf("the commit was not confirmed in time: %w", err)
	}
	return err
}

// marked is work that fails if its transaction is not the same at the end.
func marked(
	ctx context.Context, work func(tx *sql.Tx) error,
) func(tx *sql.Tx) error {
	return func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `SAVEPOINT rastrillo_whole`)
		if err != nil {
			return err
		}
		if err := work(tx); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `RELEASE SAVEPOINT rastrillo_whole`)
		if why := stopped(ctx, err); why != nil {
			return why
		}
		if err != nil {
			return fmt.Errorf("%w: %w", errEnded, err)
		}
		return nil
	}
}

// restore has conn save each statement again, as the app's other work on it
// expects, or throws it away. Setting that commits what is open, and when
// ctx has ended a rollback may not have come yet, so there is one first.
func restore(ctx context.Context, conn *sql.Conn) {
	ctx, cancel := context.WithTimeout(
		context.WithoutCancel(ctx), Patience())
	defer cancel()
	_, err := conn.ExecContext(ctx, `ROLLBACK`)
	if err == nil {
		_, err = conn.ExecContext(ctx, `SET SESSION autocommit = 1`)
	}
	if err != nil {
		conn.Raw(func(any) error { return driver.ErrBadConn })
	}
}
