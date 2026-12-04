package totp

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"time"
)

// The budget every code guess against one account draws on, whichever
// door it came through: five at once, then one more every twenty
// minutes, so a day holds at most 77. It slows a guesser and never
// locks the owner out: the next guess is never more than twenty
// minutes away, and the emailed link does not draw on it at all.
const (
	guessBurst = 5
	guessEvery = 20 * time.Minute
)

// ErrSlowed is the answer to a guess the account's budget had no room
// for. Nothing was checked; the same code may be tried again later.
var ErrSlowed = errors.New("rastrillo/totp: too many wrong codes for " +
	"this account; wait a few minutes and try again")

// guesses keeps the budgets in SQL, so a restart or a second process
// shares them.
type guesses struct {
	database *sql.DB
	now      func() time.Time
}

// take spends one guess of account's budget, false when there is none.
// One statement checks and spends, so guesses racing in parallel each
// see the others. ready_at moves on by guessEvery for each guess, from
// now or from where it stood, and a guess is allowed while it stands
// less than a burst ahead of now.
func (budget guesses) take(account string) (bool, error) {
	now, every := budget.now().UnixMilli(), guessEvery.Milliseconds()
	var ready int64
	err := budget.database.QueryRow(
		`INSERT INTO totp_guesses (account, ready_at) VALUES (?, ?)
		 ON CONFLICT (account) DO UPDATE
		 SET ready_at = max(ready_at, ?) + ?
		 WHERE ready_at <= ?
		 RETURNING ready_at`,
		accountKey(account), now+every, now, every,
		now+(guessBurst-1)*every).Scan(&ready)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return err == nil, err
}

// giveBack returns a right guess's share, so an owner is never slowed
// by their own sign-ins.
func (budget guesses) giveBack(account string) error {
	_, err := budget.database.Exec(
		`UPDATE totp_guesses SET ready_at = ready_at - ? WHERE account = ?`,
		guessEvery.Milliseconds(), accountKey(account))
	return err
}

// accountKey is hashed so the table holds no subject or address.
func accountKey(account string) string {
	sum := sha256.Sum256([]byte(account))
	return hex.EncodeToString(sum[:])
}

// Sweep forgets budgets that are full again, which is how a missing
// row reads, so it changes no answer. Call it from the app's sweep.
func (handlers *Handlers) Sweep(now time.Time) error {
	_, err := handlers.cfg.DB.Exec(
		`DELETE FROM totp_guesses WHERE ready_at <= ?`, now.UnixMilli())
	return err
}

// CheckAs is Check for a caller that may have no subject: a guess for
// a subject always draws on the subject's budget, and account names the
// budget only when subject is "". The signin package names an address
// nobody holds by the address, so an unknown address is slowed exactly
// as a known one, and no caller can give one subject a second budget.
func (handlers *Handlers) CheckAs(
	account, subject, submitted string,
) (bool, error) {
	if subject != "" {
		account = subject
	}
	step, err := handlers.guess(account, subject, submitted)
	return step >= 0, err
}

// guess spends one of account's guesses, then checks submitted against
// subject's confirmed secret, and gives the guess back when it was
// right. ErrSlowed means the budget had no guess to spend.
func (handlers *Handlers) guess(
	account, subject, submitted string,
) (int64, error) {
	allowed, err := handlers.guesses.take(account)
	if err != nil {
		return -1, err
	}
	if !allowed {
		return -1, ErrSlowed
	}
	step, err := handlers.verify(subject, submitted, true)
	if err != nil || step < 0 {
		return step, err
	}
	if err := handlers.guesses.giveBack(account); err != nil {
		handlers.cfg.Logger.Error("rastrillo/totp: give a guess back",
			"err", err)
	}
	return step, nil
}
