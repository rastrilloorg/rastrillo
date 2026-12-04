package sessions

import (
	"errors"
	"net/http"
	"time"
)

// ErrNoParent is MintFor's refusal when the request carries no live
// session to copy.
var ErrNoParent = errors.New("rastrillo/sessions: no live session to copy")

// MintFor is Mint for a copy of the session request carries, for a
// credential held somewhere other than this browser (the vault's
// Enrol). The copy expires no later than that session, and revoking or
// rotating that session ends it, so the copy can never outlive the
// sign-in it was made from. sess must name the same subject; copy the
// session's Method and AuthTime into it, so the copy is worth no more
// than its source.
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
	token, hash, err := NewToken()
	if err != nil {
		return "", err
	}
	now := store.now().UTC()
	authTime := ""
	if !sess.AuthTime.IsZero() {
		authTime = sess.AuthTime.UTC().Format(time.RFC3339)
	}
	// One statement, so the parent cannot be revoked between the check
	// that it lives and the copy that names it.
	result, err := store.cfg.DB.Exec(`INSERT INTO sessions (token_hash,
		subject, method, auth_time, created_at, expires_at, parent_hash)
		SELECT ?, subject, ?, ?, ?, min(expires_at, ?), token_hash
		FROM sessions WHERE token_hash = ? AND subject = ?
		AND expires_at > ?`,
		hash, sess.Method, authTime, now.Format(time.RFC3339),
		now.Add(store.cfg.TTL).Format(time.RFC3339), parent, sess.Subject,
		now.Format(time.RFC3339))
	if err != nil {
		return "", err
	}
	if copied, _ := result.RowsAffected(); copied == 0 {
		return "", ErrNoParent
	}
	return token, nil
}

// revokeTree is revoke's statement: the row named by the first argument
// and every copy descending from it, a copy of a copy included. An
// empty hash names nothing, or it would match every row that copies
// nothing.
const revokeTree = `WITH RECURSIVE doomed(hash) AS (
		SELECT ? WHERE ? <> ''
		UNION SELECT token_hash FROM sessions, doomed
		WHERE parent_hash = doomed.hash)
	DELETE FROM sessions WHERE token_hash IN (SELECT hash FROM doomed)`
