package gormrows

import (
	"context"
	"database/sql"
	"errors"
	"strings"

	"gorm.io/gorm"

	"amadan.net/rastrillo/rastrillo/dialect"
	"amadan.net/rastrillo/rastrillo/internal/wholetx"
)

// direct is pool, but in a transaction without GORM's own way to prepare
// statements: it has MySQL prepare one again each time, and keep them all
// until the transaction ends.
func direct(pool gorm.ConnPool) gorm.ConnPool {
	if prepared, ok := pool.(*gorm.PreparedStmtTX); ok {
		return Bare(prepared)
	}
	return pool
}

// Bare is pool without GORM's own way to prepare statements.
func Bare(pool gorm.ConnPool) gorm.ConnPool {
	switch wrapped := pool.(type) {
	case *gorm.PreparedStmtTX:
		return Bare(wrapped.Tx)
	case *gorm.PreparedStmtDB:
		return Bare(wrapped.ConnPool)
	}
	return pool
}

// fail has the transaction that pool is in, if any, save nothing, since some
// rows of several are in it. A savepoint would not do: it would also undo
// what another goroutine did meanwhile.
func (made *maker) fail(ctx context.Context, pool gorm.ConnPool, why error) {
	pool = Bare(pool)
	failing, fails := pool.(wholetx.Failer)
	ending, ends := pool.(gorm.TxCommitter)
	switch {
	case !fails && !ends:
	case made.on == dialect.Postgres && aborted(ctx, pool):
	case fails:
		failing.Fail(why)
	default:
		ending.Rollback()
	}
}

// aborted has Postgres refuse all that follows in the transaction, as it does
// after any error of its own, but for going back to a savepoint of the app's.
func aborted(ctx context.Context, pool gorm.ConnPool) bool {
	// The app may have given one Create less time than the rest.
	longer, cancel := wholetx.Outlive(ctx)
	defer cancel()
	_, err := pool.ExecContext(longer, `SELECT 1/0`)
	var servers interface{ SQLState() string }
	return errors.As(err, &servers)
}

// goBack has GORM go back to a savepoint even when the context of what
// failed has ended. GORM does not say if it cannot, and an app would save
// what was to be undone, so the whole transaction then fails.
func (made *maker) goBack(exec func(*gorm.DB)) func(*gorm.DB) {
	return func(tx *gorm.DB) {
		stmt := tx.Statement
		if tx.Error != nil || tx.DryRun ||
			!strings.HasPrefix(stmt.SQL.String(), "ROLLBACK TO ") {
			exec(tx)
			return
		}
		was := stmt.Context
		longer, cancel := wholetx.Outlive(was)
		defer cancel()
		stmt.Context = longer
		exec(tx)
		if stmt.Context = was; tx.Error != nil {
			made.fail(was, stmt.ConnPool, tx.Error)
		}
	}
}

// keepWhy has GORM report why a row failed, and not that the transaction it
// then ends has ended. An update makes rows too, those that belong to its own.
// And if none failed, the app's result is not to say that GORM tried to begin
// a transaction inside another.
func keepWhy(orm *gorm.DB) error {
	const name = "gorm:commit_or_rollback_transaction"
	keeping := func(end func(*gorm.DB)) func(*gorm.DB) {
		return func(tx *gorm.DB) {
			why := tx.Error
			end(tx)
			if why != nil && errors.Is(tx.Error, sql.ErrTxDone) {
				tx.Error = why
			}
			if result := tx.Statement.Result; result != nil {
				result.Error = tx.Error
			}
		}
	}
	all := orm.Callback()
	create, update, remove := all.Create(), all.Update(), all.Delete()
	// There is none if orm was opened with SkipDefaultTransaction.
	var err error
	if end := create.Get(name); end != nil {
		err = create.Replace(name, keeping(end))
	}
	if end := update.Get(name); end != nil {
		err = errors.Join(err, update.Replace(name, keeping(end)))
	}
	if end := remove.Get(name); end != nil {
		err = errors.Join(err, remove.Replace(name, keeping(end)))
	}
	return err
}
