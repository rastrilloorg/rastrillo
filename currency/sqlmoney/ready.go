package sqlmoney

import (
	"database/sql"

	"amadan.net/rastrillo/rastrillo/internal/sqliteonly"
)

func ready(db *sql.DB, tables []Table) error {
	if err := sqliteonly.Check(db, "currency/sqlmoney"); err != nil {
		return err
	}
	return checkNames(tables)
}
