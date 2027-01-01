// Package mysqldb opens a MySQL database for an app that uses GORM.
// db/mysqlpool is the same without it, and says which servers work and
// what every connection is set to.
//
// Create sends several rows as one statement, unless MySQL's one answer for
// them would not do: with an OnConflict that does nothing, or for rows that
// are to be told their ids if they are maps, if there is an OnConflict, if
// some came with ids of their own, or if the server's ids are not one apart.
// Nor would it for maps that do not all have the same columns, for what a
// map leaves out gets its default. Then it sends one at a time, and if one
// fails, the transaction they are in fails and saves nothing, even if the
// app goes on. RowsAffected is the rows that were made or updated, as on the
// other databases. MySQL may update another row than the one with the id that
// came, if a unique column has the same value. A struct keeps the id it came
// with all the same. So does a map, unless it is of a model whose ids MySQL
// counts up: then it is told the other's. Read the row back to be sure.
//
// Give each row a map or a struct of its own. One that is in the list twice is
// made twice, and so is a new record that several rows belong to, as on
// SQLite: create it first. If GORM may not write its id, leave it out of the
// second Create as well, with Omit, and set the foreign keys.
//
// MySQL updates the row that is there whichever unique column it has in
// common with the new one, and not only for the Columns of an OnConflict. It
// cannot do so on a condition: Create refuses a Where or a TargetWhere, and
// the transaction fails.
//
// MySQL has no zero time, and refuses a time.Time that was never set, unless
// the app's sql_mode leaves out NO_ZERO_DATE, which is there by default. Make
// the field a *time.Time if it may be missing.
package mysqldb

import (
	"context"
	"log/slog"

	gormmysql "gorm.io/driver/mysql"
	"gorm.io/gorm"

	"amadan.net/rastrillo/rastrillo/db"
	"amadan.net/rastrillo/rastrillo/db/mysqlpool"
	"amadan.net/rastrillo/rastrillo/dialect"
	"amadan.net/rastrillo/rastrillo/internal/gormwork"
	"amadan.net/rastrillo/rastrillo/migrate"
)

// Open opens the database dsn names, such as
// user:password@tcp(host:3306)/name.
func Open(
	ctx context.Context, dsn string, logger *slog.Logger,
) (*db.DB, error) {
	pool, err := mysqlpool.Open(ctx, dsn)
	if err != nil {
		return nil, err
	}
	return db.FromPool(pool,
		dialector(pool), logger)
}

// Migration makes work, which uses GORM, a migrate.Migration.Fn. work is
// given a *gorm.DB on the migration's own transaction.
func Migration(
	work func(*gorm.DB) error,
) func(context.Context, migrate.Tx) error {
	return gormwork.Fn(dialect.MySQL, dialector, work)
}

// dialector does not let GORM ask for the server's version, which it would
// do with no deadline, to allow for ones that mysqlpool refuses.
func dialector(conn gorm.ConnPool) gorm.Dialector {
	return gormmysql.New(gormmysql.Config{
		Conn: conn, SkipInitializeWithVersion: true})
}
