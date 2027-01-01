package sessions

import (
	"fmt"

	"amadan.net/rastrillo/rastrillo/dialect"
)

// statements are the package's, for one database. New makes them once,
// since every request runs find.
type statements struct {
	find, list, create, copy, tree, treeOf, all, others, hashes, whose,
	own, owned, sweep, copies string
}

func statementsFor(on dialect.Dialect) statements {
	copying, tree, sweep := copyRow, revokeTree, sweepEnded
	if on == dialect.SQLite {
		copying, tree, sweep = copyRowSQLite, revokeTreeSQLite,
			sweepEndedSQLite
	}
	return statements{
		find: on.SQL(findRow),
		list: on.SQL(`SELECT token_hash, method,
			auth_time, created_at, expires_at FROM {sessions}
			WHERE subject = ? AND subject <> '' AND expires_at > ?
			ORDER BY created_at DESC, token_hash`),
		create: on.SQL(`INSERT INTO {sessions} (token_hash, subject, method,
			auth_time, created_at, expires_at) VALUES (?, ?, ?, ?, ?, ?)`),
		copy:   on.SQL(copying),
		tree:   on.SQL(tree),
		treeOf: on.SQL(tree + ` AND subject = ?`),
		all:    on.SQL(`DELETE FROM {sessions} WHERE subject = ?`),
		others: on.SQL(`DELETE FROM {sessions} WHERE subject = ?
			AND token_hash <> ?`),
		own: on.SQL(`UPDATE {sessions} SET parent_hash = ''
			WHERE subject = ? AND token_hash = ? AND parent_hash <> ''`),
		owned: on.SQL(`SELECT COUNT(*) FROM {sessions}
			WHERE subject = ? AND token_hash = ? AND parent_hash <> ''`),
		hashes: on.SQL(`SELECT token_hash FROM {sessions} WHERE subject = ?`),
		whose: on.SQL(`SELECT subject FROM {sessions}
			WHERE token_hash = ? AND token_hash <> ''
			UNION ALL SELECT subject FROM {sessions}
			WHERE parent_hash = ? AND parent_hash <> '' LIMIT 1`),
		sweep: on.SQL(sweep),
		copies: on.SQL(fmt.Sprintf(`SELECT COUNT(*) FROM (
			SELECT token_hash FROM {sessions} WHERE subject = ?
			AND parent_hash <> '' AND expires_at > ? LIMIT %d) AS part`,
			maxCopies+1)),
	}
}

const findRow = `SELECT subject, method, auth_time, created_at, expires_at
	FROM {sessions} WHERE token_hash = ?`

// The three that follow have a version for SQLite, which is the one it had
// before there were other databases. MySQL has no min of two values, and
// no ?1; and in both servers' WITH RECURSIVE the first part decides the
// type and collation of the rest, so there it comes from the table.

const copyRow = `INSERT INTO {sessions} (token_hash,
		subject, method, auth_time, created_at, expires_at, parent_hash)
	SELECT ?, subject, ?, ?, ?,
		CASE WHEN expires_at < ? THEN expires_at ELSE ? END, token_hash
	FROM {sessions} WHERE token_hash = ? AND subject = ?
	AND subject <> '' AND expires_at > ?`

const copyRowSQLite = `INSERT INTO {sessions} (token_hash,
		subject, method, auth_time, created_at, expires_at, parent_hash)
		SELECT ?, subject, ?, ?, ?, min(expires_at, ?), token_hash
		FROM {sessions} WHERE token_hash = ? AND subject = ?
		AND subject <> '' AND expires_at > ?`

// revokeTree is revoke's statement: the row both arguments name and every
// copy descending from it, a copy of a copy included, and even when the
// row itself is gone. An empty hash names nothing, or it would match every
// row that copies nothing.
const revokeTree = `WITH RECURSIVE doomed(hash) AS (
		SELECT token_hash FROM {sessions}
		WHERE token_hash = ? AND token_hash <> ''
		UNION SELECT token_hash FROM {sessions}
		WHERE parent_hash = ? AND parent_hash <> ''
		UNION SELECT token_hash FROM {sessions}, doomed
		WHERE parent_hash = doomed.hash)
	DELETE FROM {sessions} WHERE token_hash IN (SELECT hash FROM doomed)`

const revokeTreeSQLite = `WITH RECURSIVE doomed(hash) AS (
		SELECT ? WHERE ? <> ''
		UNION SELECT token_hash FROM {sessions}, doomed
		WHERE parent_hash = doomed.hash)
	DELETE FROM {sessions} WHERE token_hash IN (SELECT hash FROM doomed)`

// sweepEnded deletes some of the rows that ended before now and that no
// other was copied from. Signing out finds copies by the rows between
// (revokeTree), so without such a row a live copy would survive it. Run until
// it finds none, it takes copies first and then what they were copied from.
// MySQL has to have the inner table to read from the one it deletes from.
var sweepEnded = fmt.Sprintf(`DELETE FROM {sessions} WHERE token_hash IN (
	SELECT token_hash FROM (SELECT token_hash FROM {sessions} AS ended
		WHERE expires_at < ? AND NOT EXISTS (SELECT 1 FROM {sessions}
			WHERE parent_hash = ended.token_hash AND parent_hash <> '')
		ORDER BY expires_at LIMIT %d) AS part)`, perPart)

// sweepEndedSQLite deletes them all at once, and keeps only those that lead
// to a live copy. It starts from the ended rows with a live copy, because
// there are few: starting from every live copy took ten times as long on
// 100,000 rows, half of them copies.
const sweepEndedSQLite = `WITH RECURSIVE needed(hash) AS (
		SELECT token_hash FROM {sessions} AS ended
		WHERE expires_at < ?1 AND EXISTS (SELECT 1 FROM {sessions}
			WHERE parent_hash = ended.token_hash AND expires_at >= ?1)
		UNION SELECT parent_hash FROM {sessions}, needed
		WHERE token_hash = needed.hash AND parent_hash <> '')
	DELETE FROM {sessions} WHERE expires_at < ?1
	AND token_hash NOT IN (SELECT hash FROM needed)`
