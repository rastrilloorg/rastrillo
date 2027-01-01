package migrate

import (
	"context"
	"database/sql"
	"slices"
	"strings"

	"amadan.net/rastrillo/rastrillo/internal/sqltext"
)

// session has MySQL show tables one way on run's connection, and notes how it
// takes quotes apart there and what else a migration depends on. That is as on
// the app's own connections, since a migration is the app's. Mysqlpool sets
// the rest that matters, such as the time zone, the same on all.
func (run *server) session(ctx context.Context) error {
	_, err := run.conn.ExecContext(ctx, `SET SESSION sql_quote_show_create = 1,
		SESSION show_create_table_verbosity = 0`)
	if err != nil {
		return err
	}
	run.settings, err = variables(ctx, run.conn, `'sql_mode',
		'default_collation_for_utf8mb4', 'default_week_format',
		'div_precision_increment', 'explicit_defaults_for_timestamp',
		'foreign_key_checks', 'group_concat_max_len', 'lc_time_names',
		'max_sort_length'`)
	if err != nil {
		return err
	}
	var all string
	err = run.conn.QueryRowContext(ctx, `SELECT @@sql_mode`).Scan(&all)
	modes := strings.Split(all, ",")
	run.quotes = sqltext.MySQLQuoting(slices.Contains(modes, "ANSI_QUOTES"),
		slices.Contains(modes, "NO_BACKSLASH_ESCAPES"))
	return err
}

// variables is what those in names, a list in SQL, are set to on conn. The
// server has them, and the modes in sql_mode, always in the same order.
func variables(
	ctx context.Context, conn *sql.Conn, names string,
) (string, error) {
	rows, err := conn.QueryContext(ctx,
		`SHOW SESSION VARIABLES WHERE variable_name IN (`+names+`)`)
	if err != nil {
		return "", err
	}
	defer rows.Close()
	var all []string
	for rows.Next() {
		var name, value string
		if err := rows.Scan(&name, &value); err != nil {
			return "", err
		}
		all = append(all, name+"="+value)
	}
	slices.Sort(all)
	return strings.Join(all, " "), rows.Err()
}

// inBackticks is a quoted name as it is under any mode. One with a doubled
// quote in it comes here as two, and stays as two without a space.
func inBackticks(name string) string {
	if name[0] != '"' {
		return name
	}
	name = strings.TrimSuffix(name[1:], `"`)
	return "`" + strings.ReplaceAll(name, "`", "``") + "`"
}
