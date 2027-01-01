// Package gormfn lets a Go migration be written against GORM without
// the migrate package itself linking an ORM.
//
// migrate hands a Go migration a migrate.Tx: the pinned connection,
// already inside the BEGIN IMMEDIATE that writes the migration's ledger
// row. Fn builds a *gorm.DB on exactly that connection, so a
// GORM-bodied migration keeps the guarantee a SQL one has — its writes
// and its ledger row commit or roll back together.
//
//	migrate.MustFromFS(fs, "notes").Add(migrate.Migration{
//		ID: "0003_backfill",
//		Fn: gormfn.Fn(func(g *gorm.DB) error { ... }),
//	})
package gormfn

import (
	"context"

	"gorm.io/gorm"

	"amadan.net/rastrillo/rastrillo/dialect"
	"amadan.net/rastrillo/rastrillo/gormlite"
	"amadan.net/rastrillo/rastrillo/internal/gormwork"
	"amadan.net/rastrillo/rastrillo/migrate"
)

// Fn adapts a GORM-bodied migration to migrate.Migration.Fn, on SQLite.
// On a server use mysqldb.Migration or postgresdb.Migration.
func Fn(f func(*gorm.DB) error) func(context.Context, migrate.Tx) error {
	return gormwork.Fn(dialect.SQLite,
		func(conn gorm.ConnPool) gorm.Dialector {
			return gormlite.Dialector{Conn: conn}
		}, f)
}
