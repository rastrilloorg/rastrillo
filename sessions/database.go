package sessions

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"amadan.net/rastrillo/rastrillo/dialect"
	"amadan.net/rastrillo/rastrillo/internal/wholetx"
)

// databaseOf is the database config's pools are on.
func databaseOf(config Config) (dialect.Dialect, error) {
	on, err := dialect.Of(config.DB)
	if err != nil {
		return on, fmt.Errorf("rastrillo/sessions: Config.DB: %w", err)
	}
	reads, err := dialect.Of(config.Reader)
	if err != nil {
		return on, fmt.Errorf("rastrillo/sessions: Config.Reader: %w", err)
	}
	if reads != on {
		return on, errors.New("rastrillo/sessions: Config.DB and " +
			"Config.Reader are different databases")
	}
	return on, nil
}

// ErrNotStorable is Mint's, MintFor's and SignIn's answer on MySQL and
// Postgres to a Subject or Method they cannot store: over 65,535 bytes,
// not UTF-8, or with a zero byte. No session is ended or made.
var ErrNotStorable = errors.New("rastrillo/sessions: the subject or " +
	"method is too long, or is not text")

// maxText is what MySQL's column holds; Postgres is given the same.
const maxText = 65535

// mintable is why sess cannot be a session, if it cannot.
func (store *Sessions) mintable(sess Session) error {
	if sess.Subject == "" {
		return ErrNoSubject
	}
	return store.storable(sess)
}

func (store *Sessions) storable(sess Session) error {
	if store.on == dialect.SQLite {
		return nil
	}
	for _, text := range []string{sess.Subject, sess.Method} {
		if len(text) > maxText || !utf8.ValidString(text) ||
			strings.ContainsRune(text, 0) {
			return ErrNotStorable
		}
	}
	return nil
}

// lookup resolves a token hash to its Session, expiry-checked.
func (store *Sessions) lookup(
	hash string, now time.Time,
) (Session, bool, error) {
	return store.lookupContext(context.Background(), hash, now)
}

// create stores a fresh session row.
func (store *Sessions) create(
	hash string, sess Session, now time.Time,
) error {
	authTime := ""
	if !sess.AuthTime.IsZero() {
		authTime = sess.AuthTime.UTC().Format(time.RFC3339)
	}
	ctx, done := store.bounded(context.Background())
	defer done()
	result, err := store.cfg.DB.ExecContext(ctx, store.sql.create,
		hash, sess.Subject, sess.Method, authTime,
		now.UTC().Format(time.RFC3339),
		now.Add(store.cfg.TTL).UTC().Format(time.RFC3339))
	if err != nil || store.on == dialect.SQLite {
		// An app's own driver for SQLite may not count, and the row is there.
		return err
	}
	if made, err := result.RowsAffected(); err != nil || made != 1 {
		return errors.Join(err, errors.New("rastrillo/sessions: the "+
			"session was not stored; is there a trigger on the table?"))
	}
	return nil
}

// bounded is the context of what is asked of the database: one that ends
// after a while on a server, which may be silent, or where another may have
// a lock. It is not the request's, since a person who signs out and closes
// the page is still to be signed out. SQLite has a limit of its own.
func (store *Sessions) bounded(
	ctx context.Context,
) (context.Context, context.CancelFunc) {
	if store.on == dialect.SQLite {
		return ctx, func() {}
	}
	return context.WithTimeout(ctx, wholetx.Patience())
}

// change is what alone runs.
type change func(ctx context.Context, tx dialect.Tx) (sql.Result, error)

// alone runs what while no other change to subject's sessions runs, so
// that a copy cannot be made from a session that is being ended and
// outlive it. All the copies of a session have its subject. SQLite runs
// one statement that writes at a time, so a change that is one statement needs
// no more there; one that is not uses together.
func (store *Sessions) alone(
	subject string, what change,
) (result sql.Result, err error) {
	if store.on == dialect.SQLite {
		return what(context.Background(), store.cfg.DB)
	}
	return store.together(subject, what)
}

// together is alone for a change of several statements: all are saved, or
// none, on SQLite too.
func (store *Sessions) together(
	subject string, what change,
) (result sql.Result, err error) {
	ctx, done := store.bounded(context.Background())
	defer done()
	err = dialect.Exclusive(ctx, store.cfg.DB,
		[]string{"sessions/" + subject}, func(tx dialect.Tx) (err error) {
			result, err = what(ctx, tx)
			return err
		})
	return result, err
}

// errKept is a delete that did not delete.
var errKept = errors.New("rastrillo/sessions: a session was not deleted; " +
	"is there a trigger or a policy on the table?")

// errCopy is a change to a copy that did not change it.
var errCopy = errors.New("rastrillo/sessions: a session is still a copy; " +
	"is there a trigger or a policy on the table?")

// revoke deletes one session row — real revocation, not just a cleared
// cookie — and every copy MintFor made from it, copies of copies too.
func (store *Sessions) revoke(hash string) error {
	subject := ""
	if store.on != dialect.SQLite {
		ctx, done := store.bounded(context.Background())
		defer done()
		var err error
		subject, err = store.subjectOf(ctx, store.cfg.DB, hash)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
	}
	_, err := store.alone(subject, func(
		ctx context.Context, tx dialect.Tx,
	) (sql.Result, error) {
		done, err := tx.ExecContext(ctx, store.sql.tree, hash, hash)
		if err != nil {
			return done, err
		}
		return done, store.gone(ctx, tx, hash, subject)
	})
	return err
}

// gone is an error if hash's session or a copy made from it is still there
// and is subject's. SQLite's delete is taken at its word.
func (store *Sessions) gone(
	ctx context.Context, tx dialect.Tx, hash, subject string,
) error {
	if store.on == dialect.SQLite {
		return nil
	}
	whose, err := store.subjectOf(ctx, tx, hash)
	if errors.Is(err, sql.ErrNoRows) || err == nil && whose != subject {
		return nil
	}
	return cmp.Or(err, errKept)
}

// subjectOf is whose session hash is, or whose copies were made from it.
// With neither, there is nothing to end, and the error is sql.ErrNoRows.
func (store *Sessions) subjectOf(
	ctx context.Context, tx dialect.Tx, hash string,
) (subject string, err error) {
	err = tx.QueryRowContext(ctx, store.sql.whose, hash, hash).Scan(&subject)
	return subject, err
}

// hashesOf are those of all subject's rows.
func (store *Sessions) hashesOf(
	ctx context.Context, tx dialect.Tx, subject string,
) (hashes []string, err error) {
	rows, err := tx.QueryContext(ctx, store.sql.hashes, subject)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var hash string
		if err := rows.Scan(&hash); err != nil {
			return nil, err
		}
		hashes = append(hashes, hash)
	}
	return hashes, rows.Err()
}
