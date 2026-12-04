package secondfactor

import (
	"database/sql"
	"errors"
	"net/http"
	"time"
)

// Guess checks a guessable proof against the half-session's budget of
// five. It spends a guess before check runs, in one statement, so
// guesses racing in parallel each see the others and no more than five
// are ever checked; a miss that spent the last ends the half-session.
// ErrExhausted means the budget is spent, by earlier guesses or by
// this miss, and the person signs in again from the first factor. A
// right guess costs nothing: Complete consumes the half-session.
func (gate *Gate) Guess(
	response http.ResponseWriter, pending Pending,
	check func() (bool, error),
) (bool, error) {
	var attempts int
	err := gate.cfg.DB.QueryRow(
		`UPDATE secondfactor_pending SET attempts = attempts + 1
		 WHERE token_hash = ? AND attempts < ? AND expires_at > ?
		 RETURNING attempts`, pending.hash, maxAttempts,
		time.Now().UTC().Format(time.RFC3339)).Scan(&attempts)
	if errors.Is(err, sql.ErrNoRows) {
		gate.end(response, pending)
		return false, ErrExhausted
	}
	if err != nil {
		return false, err
	}
	matched, err := check()
	if err != nil {
		gate.refund(pending)
		return false, err
	}
	if matched {
		return true, nil
	}
	if attempts >= maxAttempts {
		gate.end(response, pending)
		return false, ErrExhausted
	}
	return false, nil
}

// refund gives back a guess whose check failed before it judged the
// proof, such as a code the subject's own budget had no room for.
func (gate *Gate) refund(pending Pending) {
	_, err := gate.cfg.DB.Exec(`UPDATE secondfactor_pending
		SET attempts = attempts - 1 WHERE token_hash = ?`, pending.hash)
	if err != nil {
		gate.cfg.Logger.Error("rastrillo/secondfactor: refund a guess",
			"err", err)
	}
}

// end deletes the half-session and clears its cookie.
func (gate *Gate) end(response http.ResponseWriter, pending Pending) {
	_, err := gate.cfg.DB.Exec(
		`DELETE FROM secondfactor_pending WHERE token_hash = ?`, pending.hash)
	if err != nil {
		gate.cfg.Logger.Error("rastrillo/secondfactor: end a half-session",
			"err", err)
	}
	gate.setCookie(response, "", -1)
}
