package password

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
)

// check is the account email names and whether submitted is its password.
// An unknown email is checked against decoyHash, so that it costs the time
// a wrong password does and cannot be told apart by it. With an error,
// nothing was checked.
func (handlers *Handlers) check(
	ctx context.Context, email, submitted string,
) (id int64, matched bool, err error) {
	id, hash, err := handlers.cfg.Lookup(ctx, email)
	if errors.Is(err, sql.ErrNoRows) {
		_, err = VerifyContext(ctx, decoyHash, submitted)
		return 0, false, err
	}
	if err != nil {
		return 0, false, err
	}
	matched, err = VerifyContext(ctx, hash, submitted)
	return id, matched, err
}

// broke answers an attempt that an error stopped before it was judged. A
// client that has left while it waited is no failure to log, but an app's
// own deadline is: a slow database shows up there first.
func (handlers *Handlers) broke(
	response http.ResponseWriter, what, message string, err error,
) {
	if errors.Is(err, context.Canceled) {
		http.Error(response, message, http.StatusServiceUnavailable)
		return
	}
	handlers.cfg.Logger.Error("rastrillo/password: "+what, "err", err)
	http.Error(response, message, http.StatusInternalServerError)
}
