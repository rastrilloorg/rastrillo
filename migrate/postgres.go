package migrate

import (
	"cmp"
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"slices"
	"strings"

	"amadan.net/rastrillo/rastrillo/internal/sqltext"
	"amadan.net/rastrillo/rastrillo/internal/wholetx"
)

// ends are the words that begin a statement which begins or ends a
// transaction. PREPARE does only before TRANSACTION.
var ends = []string{"BEGIN", "START", "COMMIT", "END", "ROLLBACK", "ABORT"}

// inTransaction takes SQL apart into its statements. It refuses any that
// would leave the transaction it runs in, after which its changes and its
// row in the ledger could part.
func inTransaction(query string) (list []string, err error) {
	var words []string // of the statement so far
	rest := query      // from the start of the statement
	end := func(left string) {
		if len(words) > 0 {
			list = append(list, rest[:len(rest)-len(left)])
		}
		words, rest = nil, left
	}
	// depth counts the blocks open in the body of a function, whose
	// semicolons do not end the statement.
	depth := 0
	for query != "" {
		length, kind := sqltext.Postgres.Next(query)
		part := strings.ToUpper(query[:length])
		query = query[length:]
		if kind == sqltext.Comment || strings.TrimSpace(part) == "" {
			continue
		}
		if part == ";" && depth == 0 {
			end(query)
			continue
		}
		words = append(words, part)
		if len(words) == 1 && slices.Contains(ends, part) ||
			slices.Equal(words, []string{"PREPARE", "TRANSACTION"}) {
			return nil, errors.New("a migration runs in a transaction of " +
				"its own, so it cannot use " + part)
		}
		depth += opens(words, depth)
	}
	end("")
	return list, nil
}

// opens is 1 if the last word begins a block, with depth open around it,
// and -1 if it ends one.
func opens(words []string, depth int) int {
	last := words[len(words)-1]
	switch {
	case last == "ATOMIC" && len(words) > 1 &&
		words[len(words)-2] == "BEGIN", depth > 0 && last == "CASE":
		return 1
	case depth > 0 && last == "END":
		return -1
	}
	return 0
}

// oneByOne runs statements prepared, because the server then refuses two in
// one. So if a file was not taken apart as the server does it, a COMMIT
// that was missed cannot run.
func oneByOne(
	ctx context.Context, tx Tx, list []string, args ...any,
) (result sql.Result, err error) {
	result = driver.RowsAffected(0)
	for _, query := range list {
		stmt, err := tx.PrepareContext(ctx, query)
		if err != nil {
			return nil, err
		}
		result, err = stmt.ExecContext(ctx, args...)
		if err := errors.Join(err, stmt.Close()); err != nil {
			return nil, err
		}
	}
	return result, nil
}

// keepsWrites refuses what could drop a write to one of the framework's
// tables without an error: a session that was ended would go on, or a
// migration run again. Triggers that run after a write are fine.
func keepsWrites(ctx context.Context, tx Tx) error {
	var tables sql.NullString
	err := tx.QueryRowContext(ctx, `SELECT string_agg(relname, ', ')
		FROM pg_class made
		WHERE relnamespace = quote_ident(current_schema())::regnamespace
		AND relkind IN ('r', 'p') AND relname LIKE 'rastrillo\_%'
		AND (row_security_active(oid)
			OR EXISTS (SELECT 1 FROM pg_rewrite WHERE ev_class = made.oid)
			OR EXISTS (SELECT 1 FROM pg_trigger WHERE tgrelid = made.oid
				AND NOT tgisinternal AND tgtype & 2 = 2))`).Scan(&tables)
	if err == nil && tables.Valid {
		err = fmt.Errorf("migrate: a BEFORE trigger, a rule or row security "+
			"on %s can drop what Rastrillo writes; remove it", tables.String)
	}
	return err
}

// schemaNow is the schema a name alone means, or empty if there is none.
const schemaNow = `SELECT COALESCE(quote_ident(current_schema()), '')`

// startsWith is what the login's next connection will have been given for
// its schema, by ALTER ROLE or ALTER DATABASE.
const startsWith = `SELECT COALESCE(string_agg(concat_ws(' ', setdatabase,
	setrole, setting), ', ' ORDER BY setdatabase, setrole, setting), '')
	FROM pg_db_role_setting, unnest(setconfig) AS setting
	WHERE setdatabase IN (0, (SELECT oid FROM pg_database
		WHERE datname = current_database()))
	AND setrole IN (0, (SELECT oid FROM pg_roles
		WHERE rolname = session_user))
	AND (setting LIKE 'search_path=%' OR setting LIKE 'role=%')`

// begun is what a migration must leave as it was, or is put back for it.
type begun struct{ number, role, path, start string }

// postgres runs a migration on a connection of its own, since what it
// leaves there, such as a search path, is not for the next.
func (run server) postgres(
	ctx context.Context, migration Migration,
) error {
	conn, err := run.own.Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	defer evict(conn)
	return wholetx.Run(ctx, conn, false, nil, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock($1)`,
			int64(underWay))
		if err != nil {
			return err
		}
		var was begun
		err = tx.QueryRowContext(ctx, `SELECT pg_current_xact_id()::text,
			current_setting('role'), current_setting('search_path'), (`+
			startsWith+`)`).
			Scan(&was.number, &was.role, &was.path, &was.start)
		if err == nil {
			err = run.sameSchema(ctx, tx)
		}
		if err == nil {
			err = run.within(ctx, tx, migration)
		}
		if err == nil {
			err = run.settle(ctx, tx, was)
		}
		if err == nil {
			err = run.record(ctx, tx, migration)
		}
		return err
	})
}

// settle is after a migration's work. Should something in it end the
// transaction in a way inTransaction cannot see, the number of the one it
// left behind tells.
func (run server) settle(
	ctx context.Context, tx *sql.Tx, was begun,
) error {
	var number, start string
	err := tx.QueryRowContext(ctx, `SELECT pg_current_xact_id()::text, (`+
		startsWith+`)`).Scan(&number, &start)
	if err != nil {
		return err
	}
	if number != was.number {
		return errors.New("it ended the transaction it ran in")
	}
	if start != was.start {
		return fmt.Errorf("it changes the search_path or role that new "+
			"connections start with, and the next start may not find "+
			"Rastrillo's tables in %s", run.home)
	}
	_, err = tx.ExecContext(ctx, `SELECT set_config('role', $1, false),
		set_config('search_path', $2, false)`, was.role, was.path)
	if err != nil {
		return err
	}
	if err := run.sameSchema(ctx, tx); err != nil {
		return err
	}
	// The lock ends with its connection, and another instance may go on.
	if err := run.conn.PingContext(ctx); err != nil {
		return fmt.Errorf("the connection with the lock is gone: %w", err)
	}
	return nil
}

// sameSchema refuses to go on where the ledger is not. The next run would
// not find it, and begin again.
func (run server) sameSchema(ctx context.Context, tx *sql.Tx) error {
	var schema string
	err := tx.QueryRowContext(ctx, schemaNow).Scan(&schema)
	if err == nil && schema != run.home {
		err = fmt.Errorf("new connections would now use the schema %s, and "+
			"Rastrillo's tables are in %s; set the login's search_path to "+
			"%[2]s first", cmp.Or(schema, "(none)"), run.home)
	}
	return err
}
