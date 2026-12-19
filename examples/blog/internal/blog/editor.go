package blog

import (
	"context"
	"database/sql"
	"html"

	"amadan.net/rastrillo/rastrillo"
	"amadan.net/rastrillo/rastrillo/rte"
)

// RTEAssets fingerprints rte's stylesheet and scripts, served from the
// rastrillo module rather than copied into static/, so the editor's
// script and the server's codec are always the same version. One
// instance shared by the "rteAsset" template func and the /rte/ mount,
// as Assets is. The module's own imports are relative and unhashed;
// the handler serves those too, revalidated by ETag.
var RTEAssets = rastrillo.NewAssets(rte.Assets())

// plainBodiesUpgrade names the one-time rewrite in blog_upgrades.
const plainBodiesUpgrade = "posts.body: plain text to HTML"

// UpgradePlainBodies rewrites every post body stored before the editor,
// when bodies were plain text, as the HTML of the same text. It runs
// once per database: main.go calls it at every start, after the schema
// and before anything reads a post, and the first run records itself in
// blog_upgrades, in the same transaction as the rewrite, so a second
// run (or a crash halfway) can never escape a body twice.
//
// Without it the words would be read as markup. Mostly that is
// harmless, since bare text lines already read as paragraphs, but
// "x<y" would lose the "y" to a tag that never closes, and "use <b> for
// bold" would turn bold and lose the "<b>" the author wrote. Escaping
// first makes every character text, and Normalize then writes each
// line as a paragraph, which is what the post page showed before.
//
// Detecting plain text at read time instead would mean guessing
// whether "<b>" is a tag or the words "<b>", for every body, forever;
// after this runs, every stored body is the editor's HTML and nothing
// has to guess. The field here is the zero rte.Field, the full editor
// storing HTML, rather than PostBodyEditor: escaping is what makes the
// text HTML, so this is an HTML conversion whatever the field becomes
// later, and plain text yields only paragraphs, which every HTML field
// allows. Rows are rewritten in place, without moving updated_at: the
// text is unchanged, only its spelling.
func UpgradePlainBodies(ctx context.Context, database *sql.DB) error {
	tx, err := database.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	const table = `CREATE TABLE IF NOT EXISTS blog_upgrades (
        name TEXT PRIMARY KEY
    )`
	if _, err := tx.ExecContext(ctx, table); err != nil {
		return err
	}
	const record = `INSERT OR IGNORE INTO blog_upgrades (name) VALUES (?)`
	result, err := tx.ExecContext(ctx, record, plainBodiesUpgrade)
	if err != nil {
		return err
	}
	if changed, err := result.RowsAffected(); err != nil || changed == 0 {
		return err
	}
	if err := convertBodies(ctx, tx); err != nil {
		return err
	}
	return tx.Commit()
}

// Finish reading before updating so SQLite never visits a changed row
// a second time during the same scan.
func convertBodies(ctx context.Context, tx *sql.Tx) error {
	rows, err := tx.QueryContext(ctx, `SELECT id, body FROM posts`)
	if err != nil {
		return err
	}
	type post struct {
		id   int64
		body string
	}
	var posts []post
	for rows.Next() {
		var row post
		if err := rows.Scan(&row.id, &row.body); err != nil {
			rows.Close()
			return err
		}
		posts = append(posts, row)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	var asHTML rte.Field
	const update = `UPDATE posts SET body = ? WHERE id = ?`
	for _, row := range posts {
		body := asHTML.Normalize(html.EscapeString(row.body))
		if _, err := tx.ExecContext(ctx, update, body, row.id); err != nil {
			return err
		}
	}
	return nil
}
