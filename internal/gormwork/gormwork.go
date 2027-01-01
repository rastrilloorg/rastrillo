// Package gormwork is what migrate/gormfn, db/mysqldb and db/postgresdb
// share: a Go migration's transaction as a *gorm.DB.
package gormwork

import (
	"context"
	"database/sql"
	"fmt"

	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"amadan.net/rastrillo/rastrillo/dialect"
	"amadan.net/rastrillo/rastrillo/internal/gormrows"
	"amadan.net/rastrillo/rastrillo/internal/wholetx"
	"amadan.net/rastrillo/rastrillo/migrate"
)

// adapters is what to use on each database, for the error when another
// one's was.
var adapters = map[dialect.Dialect]string{
	dialect.SQLite:   "gormfn.Fn",
	dialect.MySQL:    "mysqldb.Migration",
	dialect.Postgres: "postgresdb.Migration",
}

// Fn makes work a migrate.Migration.Fn for the database on. dialector
// is GORM's for that database, on the connection it is given.
func Fn(
	on dialect.Dialect, dialector func(gorm.ConnPool) gorm.Dialector,
	work func(*gorm.DB) error,
) func(context.Context, migrate.Tx) error {
	return func(ctx context.Context, tx migrate.Tx) error {
		if is := databaseOf(tx); is != on {
			return fmt.Errorf("rastrillo: this migration's database is "+
				"%s; adapt it with %s, not %s",
				is, adapters[is], adapters[on])
		}
		// The *gorm.DB is on tx itself, never the app's pool: SQLite's
		// has one connection, which Apply holds for the whole run, and
		// another connection would be outside the transaction.
		//
		// Without SkipDefaultTransaction GORM wraps each write in a
		// transaction of its own, inside the one that is open. On a server
		// it sees that it is in one, as it does in an app's, and has a
		// savepoint for CreateInBatches.
		var pool gorm.ConnPool = tx
		if on != dialect.SQLite {
			pool = &begun{tx}
		}
		orm, err := gorm.Open(dialector(pool), &gorm.Config{
			Logger:                 logger.Default.LogMode(logger.Silent),
			SkipDefaultTransaction: on == dialect.SQLite,
		})
		if err == nil && on != dialect.SQLite {
			err = gormrows.Correct(orm, on)
		}
		if err != nil {
			return fmt.Errorf("rastrillo: open GORM in the migration's "+
				"transaction: %w", err)
		}
		// ctx has the deadline Apply was given.
		return work(orm.WithContext(ctx))
	}
}

// begun tells GORM that it is in a transaction, which is migrate's to end.
// GORM panics on one that is not a pointer when a migration tries to.
type begun struct{ migrate.Tx }

func (*begun) Commit() error   { return gorm.ErrInvalidTransaction }
func (*begun) Rollback() error { return gorm.ErrInvalidTransaction }

// StmtContext has nothing to do: GORM prepared stmt in this transaction.
func (*begun) StmtContext(_ context.Context, stmt *sql.Stmt) *sql.Stmt {
	return stmt
}

// Fail is wholetx.Failer's.
func (tx *begun) Fail(why error) {
	if failing, ok := tx.Tx.(wholetx.Failer); ok {
		failing.Fail(why)
	}
}

func databaseOf(tx migrate.Tx) dialect.Dialect {
	marker, ok := tx.(dialect.Marker)
	if !ok {
		return dialect.SQLite
	}
	for on := range adapters {
		if on.String() == marker.RastrilloDialect() {
			return on
		}
	}
	return dialect.SQLite
}
