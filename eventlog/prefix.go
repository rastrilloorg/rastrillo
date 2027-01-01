package eventlog

import (
	"database/sql"
	"fmt"

	"amadan.net/rastrillo/rastrillo/internal/sqliteonly"
)

// streamsUnderQuery is the SELECT behind streamsUnder and its bound
// arguments, so a test can ask SQLite for its plan.
func streamsUnderQuery(prefix string) (string, []any) {
	where, args := underPrefix(prefix)
	return `SELECT DISTINCT stream FROM eventlog WHERE ` + where +
		` ORDER BY stream`, args
}

// underPrefix is the WHERE clause, and its arguments, for the streams
// that start with prefix: a byte range on the primary key, not a LIKE.
// LIKE ignores case, so it read the streams of an id differing only in
// case, and it cannot use the BINARY index: under the write lock its
// scan (about 70 ms per million unrelated events) stalled every other
// writer. The range is byte order only in a UTF-8 database, which Open
// requires. An empty or all-0xFF prefix takes the open range.
func underPrefix(prefix string) (string, []any) {
	upper, ok := prefixBound(prefix)
	if !ok {
		return `stream >= ?`, []any{prefix}
	}
	return `stream >= ? AND stream < ?`, []any{prefix, upper}
}

// prefixBound is the first string in byte order that no string with
// prefix can reach: the rightmost byte below 0xFF raised by one, with
// everything after it dropped, as a carry. Raising only the last byte
// left "a\xff" with no bound, and every later stream ("b/1") came
// through the range. Only a prefix that is all 0xFF has no bound, and
// then ok is false.
func prefixBound(prefix string) (string, bool) {
	for last := len(prefix) - 1; last >= 0; last-- {
		if prefix[last] != 0xFF {
			return prefix[:last] + string([]byte{prefix[last] + 1}), true
		}
	}
	return "", false
}

// requireUTF8 refuses a database that stores text as UTF-16: SQLite
// orders text by the encoding's bytes, and in UTF-16 a stream prefix's
// byte range holds other owners' streams. db.Open refuses one too; this
// covers a *sql.DB an app opened itself. It asks SQLite's way, so it
// refuses another database first.
func requireUTF8(db *sql.DB) error {
	if err := sqliteonly.Check(db, "eventlog"); err != nil {
		return err
	}
	var encoding string
	if err := db.QueryRow(`PRAGMA encoding`).Scan(&encoding); err != nil {
		return fmt.Errorf("rastrillo/eventlog: read the encoding: %w", err)
	}
	if encoding != "UTF-8" {
		return fmt.Errorf("rastrillo/eventlog: the database stores text "+
			"as %s; the event log needs UTF-8", encoding)
	}
	return nil
}
