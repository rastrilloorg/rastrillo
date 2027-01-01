package migrate

import (
	"context"
	"slices"
	"strings"
	"time"

	"amadan.net/rastrillo/rastrillo/dialect"
)

func now() string { return time.Now().UTC().Format(time.RFC3339Nano) }

// noSuchTable is MySQL's error 1146, which the driver's Error spells out.
func noSuchTable(err error) bool {
	return strings.HasPrefix(err.Error(), "Error 1146 ")
}

// The columns are table, name, type, not null and default.
const (
	mysqlColumns = `SELECT table_name, column_name, column_type,
		is_nullable = 'NO', CASE WHEN column_default IS NULL THEN ''
		WHEN extra LIKE '%DEFAULT_GENERATED%' THEN column_default
		ELSE QUOTE(column_default) END
	FROM information_schema.columns WHERE table_schema = DATABASE()
	ORDER BY table_name, ordinal_position`
	postgresColumns = `SELECT t.relname, a.attname,
		format_type(a.atttypid, a.atttypmod), a.attnotnull,
		COALESCE(pg_get_expr(d.adbin, d.adrelid), '')
	FROM pg_class t JOIN pg_attribute a ON a.attrelid = t.oid
	LEFT JOIN pg_attrdef d ON d.adrelid = t.oid AND d.adnum = a.attnum
	WHERE t.relnamespace = quote_ident(current_schema())::regnamespace
		AND t.relkind IN ('r', 'p') AND a.attnum > 0
		AND NOT a.attisdropped
	ORDER BY t.relname, a.attnum`
)

// And here table, index, unique, primary and column. An expression in an
// index has no column.
const (
	mysqlIndexes = `SELECT table_name, index_name, non_unique = 0,
		index_name = 'PRIMARY', COALESCE(column_name, '')
	FROM information_schema.statistics WHERE table_schema = DATABASE()
	ORDER BY table_name, index_name, seq_in_index`
	postgresIndexes = `SELECT t.relname, c.relname, i.indisunique,
		i.indisprimary, COALESCE(a.attname, '')
	FROM pg_index i JOIN pg_class t ON t.oid = i.indrelid
	JOIN pg_class c ON c.oid = i.indexrelid
	CROSS JOIN LATERAL unnest(i.indkey::int2[])
		WITH ORDINALITY AS k(attnum, place)
	LEFT JOIN pg_attribute a ON a.attrelid = t.oid AND a.attnum = k.attnum
	WHERE t.relnamespace = quote_ident(current_schema())::regnamespace
		AND k.place <= i.indnkeyatts
	ORDER BY t.relname, c.relname, k.place`
)

// ReadOn is Read for any of the databases. It reads the database, or on
// Postgres the schema, that the connection is using, whichever app the
// tables belong to. Types and defaults are as the server writes them, with
// text in quotes, so an empty default is not the same as none.
func ReadOn(
	ctx context.Context, database Querier, on dialect.Dialect,
) (Snapshot, error) {
	if on == dialect.SQLite {
		return Read(ctx, database)
	}
	columns, indexes := mysqlColumns, mysqlIndexes
	if on == dialect.Postgres {
		columns, indexes = postgresColumns, postgresIndexes
	}
	tables := map[string]*Table{}
	var order []string
	rows, err := database.QueryContext(ctx, columns)
	if err != nil {
		return Snapshot{}, err
	}
	defer rows.Close()
	for rows.Next() {
		var name string
		var column Column
		err := rows.Scan(&name, &column.Name, &column.Type,
			&column.NotNull, &column.Default)
		if err != nil {
			return Snapshot{}, err
		}
		if tables[name] == nil {
			tables[name] = &Table{Name: name}
			order = append(order, name)
		}
		tables[name].Columns = append(tables[name].Columns, column)
	}
	if err := rows.Err(); err != nil {
		return Snapshot{}, err
	}
	if err := addIndexes(ctx, database, indexes, tables); err != nil {
		return Snapshot{}, err
	}
	var snap Snapshot
	for _, name := range order {
		snap.Tables = append(snap.Tables, *tables[name])
	}
	return snap, nil
}

func addIndexes(
	ctx context.Context, database Querier, query string,
	tables map[string]*Table,
) error {
	rows, err := database.QueryContext(ctx, query)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var name, index, column string
		var unique, primary bool
		err := rows.Scan(&name, &index, &unique, &primary, &column)
		if err != nil {
			return err
		}
		table := tables[name]
		if table == nil {
			continue
		}
		if primary {
			table.key(column)
			continue
		}
		last := len(table.Indexes) - 1
		if last < 0 || table.Indexes[last].Name != index {
			table.Indexes = append(table.Indexes,
				Index{Name: index, Unique: unique})
			last++
		}
		table.Indexes[last].Columns = append(table.Indexes[last].Columns,
			column)
	}
	return rows.Err()
}

// key makes column the next one of the primary key.
func (table *Table) key(column string) {
	place := 1
	for _, each := range table.Columns {
		if each.PK > 0 {
			place++
		}
	}
	for index := range table.Columns {
		if table.Columns[index].Name == column {
			table.Columns[index].PK = place
		}
	}
}

// ours leaves out the tables that are another app's.
func ours(snap Snapshot, declarations []Data) Snapshot {
	snap.Tables = slices.DeleteFunc(snap.Tables, func(table Table) bool {
		if table.Name == "rastrillo_locks" ||
			table.Name == "rastrillo_migration_steps" {
			return true
		}
		return !strings.HasPrefix(table.Name, "rastrillo_") &&
			!slices.ContainsFunc(declarations, func(decl Data) bool {
				return decl.Name == table.Name
			})
	})
	return snap
}
