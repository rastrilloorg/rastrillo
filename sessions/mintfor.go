package sessions

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"time"

	"amadan.net/rastrillo/rastrillo/dialect"
)

// ErrNoParent is MintFor's refusal when the request carries no live
// session to copy.
var ErrNoParent = errors.New("rastrillo/sessions: no live session to copy")

// ErrNoSubject answers SignIn and Mint for a Session with no Subject.
// Everyone an app signed in without an id would share one account.
var ErrNoSubject = errors.New(
	"rastrillo/sessions: a session needs a subject")

// Mint creates a session row and returns its token without touching
// any cookie — for a credential that lives somewhere other than this
// browser (the vault's copy of an instance session, say). Same TTL,
// same table, same Sweep as every other row; only the delivery
// differs. The token is the credential: hand it only to something the
// subject controls.
func (store *Sessions) Mint(sess Session) (string, error) {
	if store.cfg.Signed != nil {
		return "", ErrSigned
	}
	if err := store.mintable(sess); err != nil {
		return "", err
	}
	token, hash, err := NewToken()
	if err != nil {
		return "", err
	}
	if err := store.create(hash, sess, store.now()); err != nil {
		return "", err
	}
	return token, nil
}

// MintFor is Mint for a copy of the session request carries, for a
// credential held somewhere other than this browser (the vault's
// Enrol). The copy expires no later than that session, and revoking or
// rotating that session ends it, so the copy can never outlive the
// sign-in it was made from. sess must name the same subject; copy the
// session's Method and AuthTime into it, so the copy is worth no more
// than its source.
//
// On MySQL and Postgres a subject can have 500 copies at a time, copies of
// copies too, and another is an error.
func (store *Sessions) MintFor(
	request *http.Request, sess Session,
) (string, error) {
	if store.cfg.Signed != nil {
		return "", ErrSigned
	}
	parent, ok := store.Hash(request)
	if !ok {
		return "", ErrNoParent
	}
	if err := store.storable(sess); err != nil {
		return "", err
	}
	token, hash, err := NewToken()
	if err != nil {
		return "", err
	}
	now := store.now().UTC()
	authTime := ""
	if !sess.AuthTime.IsZero() {
		authTime = sess.AuthTime.UTC().Format(time.RFC3339)
	}
	ends := now.Add(store.cfg.TTL).Format(time.RFC3339)
	// One statement, so the parent cannot be revoked between the check
	// that it lives and the copy that names it. A row with no subject is
	// signed out (lookupContext), so it is nobody's parent.
	values := []any{hash, sess.Method, authTime, now.Format(time.RFC3339),
		ends, ends, parent, sess.Subject, now.Format(time.RFC3339)}
	if store.on == dialect.SQLite {
		values = slices.Delete(values, 4, 5) // min takes it once
	}
	copied, err := store.copied(sess.Subject, now, values)
	if err != nil {
		return "", err
	}
	if copied == 0 {
		return "", ErrNoParent
	}
	return token, nil
}

// maxCopies is how many live copies a subject's sessions may have. All are
// ended with the session they were made from, which has to go quickly, and
// MySQL follows copies of copies 1,000 times at most.
const maxCopies = 500

var errCopies = fmt.Errorf("rastrillo/sessions: the subject has %d copies "+
	"of sessions already; end some first", maxCopies)

// copied makes a copy of one of subject's sessions, and is 0 if there was
// none to copy.
func (store *Sessions) copied(
	subject string, now time.Time, values []any,
) (int64, error) {
	result, err := store.alone(subject, func(
		ctx context.Context, tx dialect.Tx,
	) (sql.Result, error) {
		result, err := tx.ExecContext(ctx, store.sql.copy, values...)
		if err != nil || store.on == dialect.SQLite {
			return result, err
		}
		var copies int
		err = tx.QueryRowContext(ctx, store.sql.copies, subject,
			now.Format(time.RFC3339)).Scan(&copies)
		if err == nil && copies > maxCopies {
			err = errCopies // and the one just made is undone
		}
		return result, err
	})
	if err != nil {
		return 0, err
	}
	count, _ := result.RowsAffected()
	return count, nil
}
