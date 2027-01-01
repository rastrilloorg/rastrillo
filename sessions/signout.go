package sessions

import (
	"net/http"
	"strconv"
)

const signOutFailed = "Could not sign you out. Try again.\n"

// SignOut ends the request's session and clears the cookie. Ending it
// deletes the row and every copy of it, because a cookie that is only
// cleared leaves a copied token working.
//
// When the row cannot be deleted, SignOut logs why, keeps the cookie and
// answers 503 with a plain "Could not sign you out. Try again.", so that
// nobody is told they are signed out while the session still works. It
// cannot stop its caller, though: a caller that then writes an answer or
// changes cookies should call TrySignOut and stop at the error.
func (store *Sessions) SignOut(
	response http.ResponseWriter, request *http.Request,
) {
	err := store.TrySignOut(response, request)
	if err == nil {
		return
	}
	store.cfg.Logger.Error("rastrillo/sessions: sign out", "err", err)
	header := response.Header()
	header.Set("Content-Type", "text/plain; charset=utf-8")
	// The length makes net/http drop a page the caller goes on to write.
	// That is a second line only: a writer that compresses or buffers the
	// answer can still send the page.
	header.Set("Content-Length", strconv.Itoa(len(signOutFailed)))
	response.WriteHeader(http.StatusServiceUnavailable)
	_, _ = response.Write([]byte(signOutFailed))
}

// TrySignOut is SignOut for a caller that answers a failure itself. On an
// error it has written nothing: the cookie is kept, so that the person can try
// again. The session still works, unless the database ended it and only the
// answer was lost.
//
// In signed mode there is no row to delete, so it cannot fail. A copy of
// the cookie stays refreshable until the subject's epoch moves or the
// session ends.
func (store *Sessions) TrySignOut(
	response http.ResponseWriter, request *http.Request,
) error {
	if store.rowsOff(request) {
		// Nothing here was minted by this store, so there is nothing of
		// its own to revoke or clear (see rowsOff).
		return nil
	}
	cookie, err := request.Cookie(store.CookieName())
	if err == nil && store.cfg.Signed == nil {
		if err := store.revoke(HashToken(cookie.Value)); err != nil {
			return err
		}
	}
	store.clearCookie(response)
	return nil
}
