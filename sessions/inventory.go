package sessions

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"slices"
	"time"

	"amadan.net/rastrillo/rastrillo/dialect"
)

// The inventory: what an app needs to show a person their own live
// sessions and let them end one. Rows are the truth of who is signed
// in (a deleted row is a dead session, whatever cookie a browser still
// holds), so this is where revocation lives; what a session looks like
// from the outside — the browser, the address it came from, when it
// was last seen — is the app's to remember, keyed by Info.Hash.

// Info is one live session as the inventory sees it: the row without
// its token. Hash is the storage hash, an opaque handle for Revoke —
// it names the row and opens nothing, so it is safe to carry in a form.
type Info struct {
	Hash string
	Session
	ExpiresAt time.Time
}

// ErrNotYours is Revoke's answer to a hash that is not one of the
// subject's sessions — an unknown row and another person's row alike,
// so a guessed handle learns nothing.
var ErrNotYours = errors.New("rastrillo/sessions: no such session for this subject")

// Hash is the storage hash of the session token r presents, whether or
// not that token resolves to a live row. It is how a handler finds its
// own row in List, and the one RevokeOthers keeps.
func (s *Sessions) Hash(r *http.Request) (string, bool) {
	if s.cfg.Signed != nil {
		// There is no row to find, and hashing a signed cookie would
		// hand out a handle that names nothing.
		return "", false
	}
	if s.rowsOff(r) {
		// The cookie may be the hub's or a sibling tenant's (see
		// rowsOff): its hash names no row of this store.
		return "", false
	}
	c, err := r.Cookie(s.CookieName())
	if err != nil || c.Value == "" {
		return "", false
	}
	return HashToken(c.Value), true
}

// List is every live session subject holds, newest first. An empty subject
// holds none: a row without one is signed out (lookupContext).
func (s *Sessions) List(subject string) ([]Info, error) {
	if s.cfg.Signed != nil {
		return nil, ErrSigned
	}
	now := s.now()
	ctx, done := s.bounded(context.Background())
	defer done()
	rows, err := s.cfg.Reader.QueryContext(ctx, s.sql.list,
		subject, now.UTC().Format(time.RFC3339))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Info
	for rows.Next() {
		var in Info
		var method, authTime, created, expires string
		if err := rows.Scan(&in.Hash, &method, &authTime, &created, &expires); err != nil {
			return nil, err
		}
		in.Subject, in.Method = subject, method
		if at, err := time.Parse(time.RFC3339, created); err == nil {
			in.At = at
		}
		if authTime != "" {
			if at, err := time.Parse(time.RFC3339, authTime); err == nil {
				in.AuthTime = at
			}
		}
		if at, err := time.Parse(time.RFC3339, expires); err == nil {
			in.ExpiresAt = at
		}
		out = append(out, in)
	}
	return out, rows.Err()
}

// Revoke ends one of subject's sessions by its Info.Hash, and every
// copy MintFor made from it, copies of copies too. The subject
// is part of the key on purpose: a handle from List is only ever
// redeemed against the person who listed it.
func (s *Sessions) Revoke(subject, hash string) error {
	if s.cfg.Signed != nil {
		return ErrSigned
	}
	result, err := s.alone(subject, func(
		ctx context.Context, tx dialect.Tx,
	) (sql.Result, error) {
		done, err := tx.ExecContext(ctx, s.sql.treeOf, hash, hash, subject)
		if err != nil {
			return done, err
		}
		return done, s.gone(ctx, tx, hash, subject)
	})
	if err != nil {
		return err
	}
	if ended, err := result.RowsAffected(); err == nil && ended == 0 {
		return ErrNotYours
	}
	return nil
}

// RevokeOthers ends every session subject holds except the one r
// presents — what a credential change does, so a stolen session does
// not outlive the password it was stolen alongside — and returns how
// many it ended. With no cookie on r, every session goes. If the one it
// keeps is a copy (MintFor), it is one no longer, or whoever holds the
// session it was made from could still sign it out.
func (s *Sessions) RevokeOthers(r *http.Request, subject string) (int, error) {
	if s.cfg.Signed != nil {
		return 0, ErrSigned
	}
	if s.rowsOff(r) {
		// Hash finds nothing to keep here, and going on would end every
		// session the subject holds, the one in use included.
		return 0, ErrPathRouted
	}
	keep, ok := s.Hash(r)
	if !ok {
		return s.RevokeAll(subject)
	}
	return s.revokeAll(s.together, subject, keep,
		func(ctx context.Context, tx dialect.Tx) (sql.Result, error) {
			if err := s.disown(ctx, tx, subject, keep); err != nil {
				return nil, err
			}
			return tx.ExecContext(ctx, s.sql.others, subject, keep)
		})
}

// disown makes subject's session with hash nobody's copy. It looks whether
// that is so, since a trigger or a policy can drop the change in silence.
func (store *Sessions) disown(
	ctx context.Context, tx dialect.Tx, subject, hash string,
) error {
	_, err := tx.ExecContext(ctx, store.sql.own, subject, hash)
	if err != nil {
		return err
	}
	var copies int
	err = tx.QueryRowContext(ctx, store.sql.owned, subject, hash).Scan(&copies)
	if err == nil && copies > 0 {
		return errCopy
	}
	return err
}

// RevokeAll ends every session subject holds, the presented one
// included: "sign out everywhere". The caller clears its own cookie.
func (s *Sessions) RevokeAll(subject string) (int, error) {
	if s.cfg.Signed != nil {
		return 0, ErrSigned
	}
	return s.revokeAll(s.alone, subject, "",
		func(ctx context.Context, tx dialect.Tx) (sql.Result, error) {
			return tx.ExecContext(ctx, s.sql.all, subject)
		})
}

// revokeAll ends subject's sessions but keep, and says how many. run is
// alone or together, and end is what ends them.
func (store *Sessions) revokeAll(
	run func(subject string, what change) (sql.Result, error),
	subject, keep string, end change,
) (int, error) {
	result, err := run(subject, func(
		ctx context.Context, tx dialect.Tx,
	) (sql.Result, error) {
		if store.on == dialect.SQLite {
			return end(ctx, tx)
		}
		before, err := store.hashesOf(ctx, tx, subject)
		if err != nil {
			return nil, err
		}
		done, err := end(ctx, tx)
		if err != nil {
			return nil, err
		}
		after, err := store.hashesOf(ctx, tx, subject)
		if err != nil {
			return nil, err
		}
		for _, hash := range after {
			// One that was not there before has just signed in.
			if hash != keep && slices.Contains(before, hash) {
				return nil, errKept
			}
		}
		return done, nil
	})
	if err != nil {
		return 0, err
	}
	ended, err := result.RowsAffected()
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return 0, err
	}
	return int(ended), nil
}
