package migrate

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"sync"

	"amadan.net/rastrillo/rastrillo/dialect"
	"amadan.net/rastrillo/rastrillo/internal/sqltext"
)

// guarded is what a Go migration gets on a server. It refuses what would
// end the transaction, and a failure after that could not be undone.
type guarded struct {
	tx *sql.Tx
	on dialect.Dialect
	// quotes is how MySQL takes quotes apart here.
	quotes sqltext.Rules

	mutex   sync.Mutex // a migration may use several goroutines
	refused error
	check   undoable
	// ready has prepared statements by their text. The transaction keeps
	// each until it ends, and a backfill may run one for every row.
	ready map[string]*sql.Stmt
	// once has the texts that ran without values, and may not again.
	once map[string]bool
	// changes counts what may have changed the schema.
	changes int
}

// RastrilloDialect lets an adapter for an ORM ask which database it is.
func (tx *guarded) RastrilloDialect() string { return tx.on.String() }

// allow takes a query apart, or refuses it.
func (tx *guarded) allow(
	ctx context.Context, query string,
) (list []string, err error) {
	if savepoint.MatchString(query) {
		return []string{query}, nil
	}
	tx.mutex.Lock()
	defer tx.mutex.Unlock()
	if tx.on == dialect.MySQL {
		err = tx.rowsOnly(ctx, query)
	} else {
		list, err = inTransaction(query)
	}
	if err != nil && tx.refused == nil {
		tx.refused = err
	}
	return list, err
}

// Fail is wholetx.Failer's.
func (tx *guarded) Fail(why error) { tx.keep(why) }

// keep has the migration fail for err even if it drops it, or it has
// nowhere to go, as from QueryRowContext.
func (tx *guarded) keep(err error) {
	tx.mutex.Lock()
	defer tx.mutex.Unlock()
	if tx.refused == nil {
		tx.refused = err
	}
}

func (tx *guarded) refusal() error {
	tx.mutex.Lock()
	defer tx.mutex.Unlock()
	return tx.refused
}

// savepoint is a statement about one, as GORM has for a transaction inside
// another. The migration's own goes on.
var savepoint = regexp.MustCompile("(?i)^\\s*(?:SAVEPOINT|" +
	"RELEASE\\s+SAVEPOINT|ROLLBACK\\s+TO(?:\\s+SAVEPOINT)?)\\s+\\w+\\s*;?\\s*$")

// rowsOnly refuses to change a schema, for which MySQL would commit the
// migration there and then.
func (tx *guarded) rowsOnly(ctx context.Context, query string) error {
	list, err := statements(query, tx.quotes)
	if err != nil || len(list) > 1 || len(list) == 1 && list[0].tables != nil {
		return errors.New("a Go migration on MySQL can only read and " +
			"change rows, one statement at a time; put changes to the " +
			"schema in a SQL file")
	}
	if len(list) == 0 {
		return nil
	}
	return tx.check.refuse(ctx, tx.tx, list[0])
}

func (tx *guarded) ExecContext(
	ctx context.Context, query string, args ...any,
) (sql.Result, error) {
	list, err := tx.allow(ctx, query)
	if err != nil {
		return nil, err
	}
	if tx.on == dialect.Postgres {
		if slices.ContainsFunc(list, changesMore) {
			defer tx.changed()
		}
		if len(list) == 1 {
			query = list[0] // repeats knows it so, without what follows
		}
		if len(args) > 0 || tx.repeats(list) {
			stmt, err := tx.reuse(ctx, query)
			if err != nil {
				return nil, err
			}
			return stmt.ExecContext(ctx, args...)
		}
		return oneByOne(ctx, tx.tx, list)
	}
	return tx.tx.ExecContext(ctx, query, args...)
}

// manyOnce is how many statements without values are remembered. One with
// its values written into it is not worth keeping: each is another.
const manyOnce = 100

// repeats is whether list is one statement that only changes rows, and has
// run before. With no room for another, some earlier one is forgotten, but by
// chance: a migration may go round more than there is room for, and each of
// them is kept in the end.
func (tx *guarded) repeats(list []string) bool {
	if len(list) != 1 || changesMore(list[0]) {
		return false
	}
	tx.mutex.Lock()
	defer tx.mutex.Unlock()
	if tx.ready[list[0]] != nil {
		return true
	}
	if tx.once[list[0]] {
		delete(tx.once, list[0])
		return true
	}
	if tx.once == nil {
		tx.once = map[string]bool{}
	}
	for earlier := range tx.once { // Go picks one at random
		if len(tx.once) < manyOnce {
			break
		}
		delete(tx.once, earlier)
	}
	tx.once[list[0]] = true
	return false
}

func (tx *guarded) QueryContext(
	ctx context.Context, query string, args ...any,
) (*sql.Rows, error) {
	if tx.on == dialect.Postgres {
		if changesMore(query) {
			defer tx.changed()
		}
		stmt, err := tx.reuse(ctx, query)
		if err != nil {
			return nil, err
		}
		return stmt.QueryContext(ctx, args...)
	}
	if _, err := tx.allow(ctx, query); err != nil {
		return nil, err
	}
	return tx.tx.QueryContext(ctx, query, args...)
}

func (tx *guarded) QueryRowContext(
	ctx context.Context, query string, args ...any,
) *sql.Row {
	if tx.on == dialect.Postgres {
		if changesMore(query) {
			defer tx.changed()
		}
		stmt, err := tx.reuse(ctx, query)
		if err == nil {
			return stmt.QueryRowContext(ctx, args...)
		}
		tx.keep(err)
	} else if _, err := tx.allow(ctx, query); err == nil {
		return tx.tx.QueryRowContext(ctx, query, args...)
	}
	// A row that has only an error is made by asking too late.
	ended, end := context.WithCancel(ctx)
	end()
	return tx.tx.QueryRowContext(ended, `SELECT 1`)
}

// reuse prepares a query on Postgres, which refuses more than one
// statement that way.
func (tx *guarded) reuse(
	ctx context.Context, query string,
) (*sql.Stmt, error) {
	if _, err := tx.allow(ctx, query); err != nil {
		return nil, err
	}
	tx.mutex.Lock()
	defer tx.mutex.Unlock()
	if stmt := tx.ready[query]; stmt != nil {
		return stmt, nil
	}
	stmt, err := tx.tx.PrepareContext(ctx, tx.asOfNow(query))
	if err != nil {
		return nil, err
	}
	if tx.ready == nil {
		tx.ready = map[string]*sql.Stmt{}
	}
	tx.ready[query] = stmt
	return stmt, nil
}

// changed has each query prepared again, and is called when a change is
// done, so that nothing prepared while it ran is kept. Postgres refuses a
// statement whose columns have changed since it was prepared, and one whose
// name now means a new table would go on using the old. Those there are stay
// open, since another goroutine may be about to run one.
func (tx *guarded) changed() {
	tx.mutex.Lock()
	defer tx.mutex.Unlock()
	tx.changes++
	tx.ready = nil
}

// asOfNow gives a query a text of its own for the schema as it is now. The
// driver hands on a statement that is open and has the same text, such as
// one that the migration prepared for itself. The caller has the mutex.
func (tx *guarded) asOfNow(query string) string {
	return fmt.Sprintf("%s\n/* after %d changes */", query, tx.changes)
}

// changesMore is whether a statement may change more than rows. SELECT INTO
// makes a table. What a function does cannot be seen.
func changesMore(statement string) bool {
	last := ""
	for statement != "" {
		length, kind := sqltext.Postgres.Next(statement)
		word := strings.ToUpper(strings.TrimSpace(statement[:length]))
		statement = statement[length:]
		if kind == sqltext.Comment || word == "" {
			continue
		}
		if last == "" && !slices.Contains([]string{"SELECT", "INSERT",
			"UPDATE", "DELETE", "MERGE", "WITH", "VALUES", "SAVEPOINT",
			"RELEASE"}, word) {
			return true
		}
		if word == "INTO" && last != "INSERT" && last != "MERGE" {
			return true
		}
		last = word
	}
	return false
}

// PrepareContext refuses what may change the schema. Nothing would say when
// it runs, and so when other statements are to be prepared again.
func (tx *guarded) PrepareContext(
	ctx context.Context, query string,
) (*sql.Stmt, error) {
	if _, err := tx.allow(ctx, query); err != nil {
		return nil, err
	}
	if tx.on == dialect.MySQL {
		return tx.tx.PrepareContext(ctx, query)
	}
	if changesMore(query) {
		err := errors.New("a Go migration cannot prepare a statement that " +
			"may change the schema; run it with ExecContext")
		tx.keep(err)
		return nil, err
	}
	tx.mutex.Lock()
	defer tx.mutex.Unlock()
	return tx.tx.PrepareContext(ctx, tx.asOfNow(query))
}
