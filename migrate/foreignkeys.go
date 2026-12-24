package migrate

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"
)

// foreignKey is one foreign key of one table. from and to are its columns,
// quoted, as a list for SQL; to is empty where the key names none and so
// means the parent's primary key.
type foreignKey struct {
	child, parent string
	from, to      string
	// parentExists makes a key whose parent table is gone unequal to the
	// key it was, so laterCheck leaves it alone.
	parentExists bool
}

// A keyCheck refuses rows that point at a missing parent row.
type keyCheck func(ctx context.Context, conn *sql.Conn) error

// probeTable stands in for a table, with one of its foreign keys.
const probeTable = "rastrillo_foreign_key_probe"

// checkForeignKeys is the check after a table rebuild, over the whole
// database. SQLite cannot check a key whose parent columns have no unique
// index, and then checks nothing else either. A later migration may add
// that index, so such a key passes here, and every other one is checked.
func checkForeignKeys(ctx context.Context, conn *sql.Conn) error {
	keys, err := foreignKeys(ctx, conn)
	if err != nil {
		return err
	}
	for start := 0; start < len(keys); {
		table, end := keys[start].child, start
		for end < len(keys) && keys[end].child == table {
			end++
		}
		err := checkTable(ctx, conn, table)
		if isUncheckable(err) {
			err = checkEach(ctx, conn, keys[start:end])
		}
		if err != nil {
			return err
		}
		start = end
	}
	return nil
}

// laterCheck is the check for a migration that is no rebuild itself. A
// rebuild before it may have passed a key that SQLite could not check. If
// this migration adds the index, the key's rows are checked in the same
// transaction, so that a broken row stops every start and not only the
// first. Without a rebuild there is nothing to make good, and an app may
// have started with such rows for years.
func laterCheck(
	ctx context.Context, conn *sql.Conn, afterRebuild bool,
) (keyCheck, error) {
	var passed []foreignKey
	if afterRebuild {
		keys, err := foreignKeys(ctx, conn)
		if err != nil {
			return nil, err
		}
		for _, key := range keys {
			err := checkAlone(ctx, conn, key, false)
			if err != nil && !isUncheckable(err) {
				return nil, err
			}
			if err != nil {
				passed = append(passed, key)
			}
		}
	}
	return func(ctx context.Context, conn *sql.Conn) error {
		if len(passed) == 0 {
			return nil
		}
		keys, err := foreignKeys(ctx, conn)
		if err != nil {
			return err
		}
		return checkEach(ctx, conn, slices.DeleteFunc(passed,
			func(key foreignKey) bool { return !slices.Contains(keys, key) }))
	}, nil
}

// foreignKeys returns the foreign keys of every table, by table.
func foreignKeys(
	ctx context.Context, conn *sql.Conn,
) (keys []foreignKey, err error) {
	rows, err := conn.QueryContext(ctx, `
		SELECT child.name, key.seq, key."table", key."from", key."to",
			EXISTS (SELECT 1 FROM sqlite_master AS parent
				WHERE parent.type = 'table'
				AND lower(parent.name) = lower(key."table"))
		FROM sqlite_master AS child,
			pragma_foreign_key_list(child.name) AS key
		WHERE child.type = 'table'
		ORDER BY child.name, key.id, key.seq`)
	if err != nil {
		return nil, fmt.Errorf("list foreign keys: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var key foreignKey
		var position int
		var from string
		var to sql.NullString
		if err := rows.Scan(&key.child, &position, &key.parent, &from, &to,
			&key.parentExists); err != nil {
			return nil, fmt.Errorf("list foreign keys: %w", err)
		}
		if position == 0 {
			keys = append(keys, key)
		}
		last := &keys[len(keys)-1]
		last.from = addColumn(last.from, from)
		if to.Valid {
			last.to = addColumn(last.to, to.String)
		}
	}
	return keys, rows.Err()
}

func addColumn(list, column string) string {
	if list == "" {
		return quote(column)
	}
	return list + ", " + quote(column)
}

func quote(name string) string {
	return `"` + strings.ReplaceAll(name, `"`, `""`) + `"`
}

// checkTable has SQLite check every foreign key of one table.
func checkTable(
	ctx context.Context, conn *sql.Conn, table string,
) error {
	// The table's row is NULL for a WITHOUT ROWID table.
	var row sql.NullInt64
	var parent string
	var definition int
	err := conn.QueryRowContext(ctx, `SELECT "rowid", "parent", "fkid"
		FROM pragma_foreign_key_check(?)`, table).
		Scan(&row, &parent, &definition)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("foreign_key_check: %w", err)
	}
	where := table
	if row.Valid {
		where += fmt.Sprintf(" row %d", row.Int64)
	}
	return brokenKey{fmt.Sprintf("%s has a foreign key (definition #%d)",
		where, definition), parent}
}

// checkEach checks keys one by one, and passes those SQLite cannot check.
func checkEach(
	ctx context.Context, conn *sql.Conn, keys []foreignKey,
) error {
	for _, key := range keys {
		err := checkAlone(ctx, conn, key, true)
		if errors.As(err, new(brokenKey)) {
			return brokenKey{fmt.Sprintf(
				"%s has a row with a foreign key (%s)",
				key.child, key.from), key.parent}
		}
		if err != nil && !isUncheckable(err) {
			return err
		}
	}
	return nil
}

// checkAlone checks one key without its table's other keys, on a table made
// for it and rolled back. Only SQLite knows which index will do for a key,
// and how it compares the values. Without withRows it only finds out
// whether the key can be checked.
func checkAlone(
	ctx context.Context, conn *sql.Conn, key foreignKey, withRows bool,
) (err error) {
	if _, err := conn.ExecContext(ctx, "SAVEPOINT "+probeTable); err != nil {
		return err
	}
	defer func() {
		_, undoErr := conn.ExecContext(context.WithoutCancel(ctx),
			"ROLLBACK TO "+probeTable+"; RELEASE "+probeTable)
		if err == nil {
			err = undoErr
		}
	}()
	parent := quote(key.parent)
	if key.to != "" {
		parent += " (" + key.to + ")"
	}
	// Deferred, or the copy below would fail at the first broken row where
	// foreign keys are on, with an error that names neither table.
	if _, err := conn.ExecContext(ctx, fmt.Sprintf("CREATE TABLE %s (%s, "+
		"FOREIGN KEY (%s) REFERENCES %s DEFERRABLE INITIALLY DEFERRED)",
		probeTable, key.from, key.from, parent)); err != nil {
		return err
	}
	err = checkTable(ctx, conn, probeTable)
	if err != nil || !withRows {
		return err
	}
	if _, err := conn.ExecContext(ctx, fmt.Sprintf(
		"INSERT INTO %s SELECT %s FROM %s",
		probeTable, key.from, quote(key.child))); err != nil {
		return err
	}
	return checkTable(ctx, conn, probeTable)
}

// isUncheckable reports SQLite's error for a foreign key whose parent
// columns have no unique index. It has no code of its own.
func isUncheckable(err error) bool {
	return err != nil && strings.Contains(err.Error(), "foreign key mismatch")
}

// brokenKey is a row that points at a missing parent row.
type brokenKey struct{ holder, parent string }

func (broken brokenKey) Error() string {
	return fmt.Sprintf("foreign_key_check failed: table %s "+
		"referencing missing row in %s — this may be a pre-existing "+
		"violation unrelated to this migration, since the check covers "+
		"the whole database", broken.holder, broken.parent)
}
