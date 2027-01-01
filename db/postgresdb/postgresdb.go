// Package postgresdb opens a Postgres database for an app that uses
// GORM. db/postgrespool is the same without it, and says which servers
// work and what every connection is set to.
//
// Create sends several rows as one statement, unless some that were there
// already may be left alone, by DoNothing or a Where, and others are to be
// told their ids. Postgres does not say which is which, so it sends those one
// at a time, and maps that are to be told their ids too, or that do not all
// have the same columns: what a map does not have gets its default. If one of
// them fails, so does the transaction they are in.
//
// Give each row a map or a struct of its own. One that is in the list twice is
// made twice, and so is a new record that several rows belong to, as on
// SQLite: create it first. If GORM may not write its id, leave it out of the
// second Create as well, with Omit, and set the foreign keys.
package postgresdb

import (
	"context"
	"log/slog"

	gormpostgres "gorm.io/driver/postgres"
	"gorm.io/gorm"

	"amadan.net/rastrillo/rastrillo/db"
	"amadan.net/rastrillo/rastrillo/db/postgrespool"
	"amadan.net/rastrillo/rastrillo/dialect"
	"amadan.net/rastrillo/rastrillo/internal/gormwork"
	"amadan.net/rastrillo/rastrillo/migrate"
)

// Open opens the database dsn names, such as
// postgres://user:password@host/name.
func Open(
	ctx context.Context, dsn string, logger *slog.Logger,
) (*db.DB, error) {
	pool, err := postgrespool.Open(ctx, dsn)
	if err != nil {
		return nil, err
	}
	return db.FromPool(pool,
		gormpostgres.New(gormpostgres.Config{Conn: pool}), logger)
}

// Migration makes work, which uses GORM, a migrate.Migration.Fn. work is
// given a *gorm.DB on the migration's own transaction.
//
// After a change to the schema, use no session with PrepareStmt, not even a
// new one: GORM keeps the statements for all of them, and Postgres may have
// settled which table each is about before the change.
func Migration(
	work func(*gorm.DB) error,
) func(context.Context, migrate.Tx) error {
	return gormwork.Fn(dialect.Postgres,
		func(conn gorm.ConnPool) gorm.Dialector {
			return gormpostgres.New(gormpostgres.Config{Conn: conn})
		}, work)
}
