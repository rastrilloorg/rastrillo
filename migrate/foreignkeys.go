package migrate

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
)

// checkForeignKeys refuses a row that points at a missing parent row, in
// any table of the database. It asks table by table, because SQLite stops
// at the first key whose parent columns have no unique index, and a later
// migration may add that. The table with such a key is passed over, so a
// broken row in it is not found, neither now nor when the index comes.
func checkForeignKeys(ctx context.Context, conn *sql.Conn) error {
	tables, err := tableNames(ctx, conn)
	if err != nil {
		return fmt.Errorf("foreign_key_check: %w", err)
	}
	for _, table := range tables {
		if err := checkTable(ctx, conn, table); err != nil {
			return err
		}
	}
	return nil
}

func tableNames(
	ctx context.Context, conn *sql.Conn,
) (names []string, err error) {
	rows, err := conn.QueryContext(ctx,
		"SELECT name FROM main.sqlite_master WHERE type = 'table'")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, err
		}
		names = append(names, name)
	}
	return names, rows.Err()
}

func checkTable(
	ctx context.Context, conn *sql.Conn, table string,
) error {
	// The row is NULL for a WITHOUT ROWID table.
	var row sql.NullInt64
	var parent string
	var definition int
	// 'main', or a temporary table of the same name is checked instead.
	err := conn.QueryRowContext(ctx, `SELECT "rowid", "parent", "fkid"
		FROM pragma_foreign_key_check(?, 'main')`, table).
		Scan(&row, &parent, &definition)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	// The key without its index. SQLite has no code of its own for it.
	if err != nil && strings.Contains(err.Error(), "foreign key mismatch") {
		return nil
	}
	if err != nil {
		return fmt.Errorf("foreign_key_check: %w", err)
	}
	where := table
	if row.Valid {
		where += fmt.Sprintf(" row %d", row.Int64)
	}
	return fmt.Errorf("foreign_key_check failed after rebuild: table %s "+
		"has a foreign key (definition #%d) referencing missing row in "+
		"%s — this may be a pre-existing violation unrelated to this "+
		"migration, since the check covers the whole database",
		where, definition, parent)
}
