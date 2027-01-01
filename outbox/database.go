package outbox

import (
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"gorm.io/gorm"

	"amadan.net/rastrillo/rastrillo/db"
	"amadan.net/rastrillo/rastrillo/dialect"
	"amadan.net/rastrillo/rastrillo/internal/wholetx"
)

// tableThere counts the outbox's table in the database in use.
var tableThere = map[dialect.Dialect]string{
	dialect.SQLite: `SELECT count(*) FROM sqlite_master
		WHERE type = 'table' AND name = 'rastrillo_outbox'`,
	dialect.MySQL: `SELECT count(*) FROM information_schema.tables
		WHERE table_schema = DATABASE()
			AND table_name = 'rastrillo_outbox'`,
	dialect.Postgres: `SELECT count(*) FROM pg_tables
		WHERE schemaname = current_schema()
			AND tablename = 'rastrillo_outbox'`,
}

// ownTable is the outbox's name with its schema or database.
func ownTable(database *db.DB, on dialect.Dialect) (name string, err error) {
	if on == dialect.SQLite {
		return "rastrillo_outbox", nil
	}
	err = database.Reader().QueryRow(map[dialect.Dialect]string{
		dialect.MySQL: "SELECT CONCAT('`', REPLACE(DATABASE(), '`', '``')," +
			" '`.rastrillo_outbox')",
		dialect.Postgres: `SELECT quote_ident(current_schema()) ||
			'.rastrillo_outbox'`,
	}[on]).Scan(&name)
	return name, err
}

// whole is dialect.SQL with the table's whole name. An app may leave one of
// the pool's connections in another database or schema, with another outbox.
func (box *Box) whole(query string) string {
	if box.on != dialect.SQLite {
		return strings.ReplaceAll(box.on.SQL(query), "rastrillo_outbox",
			box.table)
	}
	// There is one text for each place that asks, since a list is one value.
	if text, there := box.texts.Load(query); there {
		return text.(string)
	}
	text := box.on.SQL(query)
	box.texts.Store(query, text)
	return text
}

// inTransaction is GORM's Transaction, except that MySQL saves nothing of
// fn's after an error that ended it.
func (box *Box) inTransaction(
	ctx context.Context, fn func(tx *gorm.DB) error,
) error {
	if box.on != dialect.MySQL {
		return box.database.G.WithContext(ctx).Transaction(fn)
	}
	conn, err := box.database.Writer().Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	return wholetx.Run(ctx, conn, true, nil, func(tx *sql.Tx) error {
		session := box.database.G.Session(&gorm.Session{
			NewDB: true, Context: ctx})
		session.Statement.ConnPool = tx
		return fn(session)
	})
}

// query reads with a statement written as dialect.SQL takes it.
func (box *Box) query(
	ctx context.Context, query string, args ...any,
) (*sql.Rows, error) {
	return box.database.Reader().QueryContext(ctx, box.whole(query), args...)
}

// names is a list for the right side of IN, and its values. SQLite takes
// it as one, since a statement there may have few.
func (box *Box) names(names []string) (list string, args []any) {
	if box.on == dialect.SQLite {
		text, _ := json.Marshal(names) // strings always can be
		return `(SELECT value FROM json_each(?))`, []any{string(text)}
	}
	for _, name := range names {
		args = append(args, name)
	}
	return box.on.In(len(names)), args
}

// change runs one statement that writes, and reports the rows it matched.
// On a server it runs again when another transaction got in its way.
func (box *Box) change(
	ctx context.Context, query string, args ...any,
) (matched int64, err error) {
	query = box.whole(query)
	if box.on == dialect.SQLite {
		return affected(box.database.Writer().ExecContext(ctx, query,
			args...))
	}
	err = dialect.Exclusive(ctx, box.database.Writer(), nil,
		func(tx dialect.Tx) (err error) {
			matched, err = affected(tx.ExecContext(ctx, query, args...))
			return err
		})
	return matched, err
}

func affected(result sql.Result, err error) (int64, error) {
	if err != nil {
		return 0, err
	}
	return result.RowsAffected()
}

// execer is what a caller's transaction runs a statement with.
type execer interface {
	ExecContext(ctx context.Context, query string,
		args ...any) (sql.Result, error)
	QueryContext(ctx context.Context, query string,
		args ...any) (*sql.Rows, error)
}

// queued is a row to insert.
type queued struct {
	kind, key, owner, payload string
	due, now                  int64
}

const insertRow = `INSERT INTO rastrillo_outbox
	(kind, [key], owner, payload, state, attempts, due_at, created_at)
	VALUES (?, ?, ?, ?, 'queued', 0, ?, ?)`

const conflictIgnored = ` ON CONFLICT (kind, [key]) DO NOTHING`

// The caller's connection may use another character set than the table's,
// and a server would then convert the text as if it were in that one. As
// bytes, it is what we say it is. MySQL converts bytes too, before a
// statement sees them, so there they are in letters that no conversion
// changes.
//
// A plain INSERT that finds the key on MySQL leaves the transaction with a
// shared lock on it, and two that go on to write near it then end each
// other. An update of what was found takes the lock for itself alone. The
// id it reports is ours to set, and no new row has 0.
//
// Under MySQL's usual isolation, either also locks the end of the table
// until the transaction ends, and nobody else can add a row. So a key is
// looked for first, and only one gets that far that was added since the
// transaction first read anything.
const (
	findRowMySQL = `SELECT id FROM rastrillo_outbox WHERE kind = ?
	AND [key] = CONVERT(FROM_BASE64(?) USING utf8mb4)
		COLLATE utf8mb4_0900_bin`
	insertRowMySQL = `INSERT INTO rastrillo_outbox
	(kind, [key], owner, payload, state, attempts, due_at, created_at)
	VALUES (?, CONVERT(FROM_BASE64(?) USING utf8mb4),
		CONVERT(FROM_BASE64(?) USING utf8mb4),
		CONVERT(FROM_BASE64(?) USING utf8mb4), 'queued', 0, ?, ?)
	ON DUPLICATE KEY UPDATE
		attempts = attempts + LAST_INSERT_ID(0)`
	insertRowPostgres = `INSERT INTO rastrillo_outbox
	(kind, [key], owner, payload, state, attempts, due_at, created_at)
	VALUES (?, convert_from(?::bytea, 'UTF8'),
		convert_from(?::bytea, 'UTF8'),
		convert_from(?::bytea, 'UTF8'), 'queued', 0, ?, ?)` +
		conflictIgnored
)

func (row queued) values(on dialect.Dialect) []any {
	if on == dialect.Postgres {
		var owner []byte
		if row.owner != "" {
			owner = []byte(row.owner)
		}
		return []any{row.kind, []byte(row.key), owner, []byte(row.payload),
			row.due, row.now}
	}
	text := func(plain string) string { return plain }
	if on == dialect.MySQL {
		text = inLetters
	}
	var owner any
	if row.owner != "" {
		owner = text(row.owner)
	}
	return []any{row.kind, text(row.key), owner, text(row.payload), row.due,
		row.now}
}

func inLetters(text string) string {
	return base64.StdEncoding.EncodeToString([]byte(text))
}

// insert writes row with tx, which may be on a pool this package knows
// nothing about. created is false when the kind has the key already.
func (row queued) insert(
	ctx context.Context, tx execer, box *Box,
) (created bool, err error) {
	on := box.on
	query := map[dialect.Dialect]string{
		dialect.SQLite:   insertRow + conflictIgnored,
		dialect.MySQL:    insertRowMySQL,
		dialect.Postgres: insertRowPostgres,
	}[on]
	if on == dialect.MySQL {
		if there, err := row.there(ctx, tx, box); there || err != nil {
			return false, err
		}
	}
	result, err := tx.ExecContext(ctx, box.whole(query), row.values(on)...)
	if err != nil {
		return false, err
	}
	if on == dialect.MySQL {
		id, err := result.LastInsertId()
		return id != 0, err
	}
	written, err := result.RowsAffected()
	return written == 1, err
}

// there is whether MySQL has the key. The first read locks nothing, unless
// the transaction is SERIALIZABLE, but may find a row that is about to be
// undone, or that has been deleted since the transaction began. So one it
// finds is read again as it is now, with a lock on that key alone.
func (row queued) there(
	ctx context.Context, tx execer, box *Box,
) (bool, error) {
	for _, lock := range []string{"", " FOR SHARE"} {
		some, err := row.found(ctx, tx, box.whole(findRowMySQL+lock))
		if err != nil || !some {
			return false, err
		}
	}
	return true, nil
}

// found does not use QueryRow: GORM's prepared statements give an empty
// sql.Row when they fail, and Scan panics on it. It reads to the end, since
// a MySQL pool that is not ours no longer heeds ctx once rows are closed.
func (row queued) found(
	ctx context.Context, tx execer, query string,
) (bool, error) {
	rows, err := tx.QueryContext(ctx, query, row.kind, inLetters(row.key))
	if err != nil {
		return false, err
	}
	defer rows.Close()
	some := false
	for rows.Next() {
		some = true
	}
	return some, rows.Err()
}

// maxOwner is how many bytes MySQL's column holds. A connection that is
// not strict would cut a longer one short.
const maxOwner = 65535

// storable refuses what a server cannot store. The payload is JSON, which
// always can be.
func (row queued) storable(on dialect.Dialect) error {
	if on == dialect.SQLite {
		return nil
	}
	for name, text := range map[string]string{
		"key": row.key, "owner": row.owner} {
		if text != asText(text) {
			return fmt.Errorf("outbox: the %s is not UTF-8 text, or has a "+
				"zero byte in it", name)
		}
	}
	if len(row.owner) > maxOwner {
		return errors.New("outbox: the owner is too long")
	}
	return nil
}

// asText replaces what a server cannot store as text.
func asText(text string) string {
	return strings.ReplaceAll(strings.ToValidUTF8(text, "\uFFFD"),
		"\x00", "\uFFFD")
}
