package auth

import "net/http"

// Signout is POST /signout: revoke the session row (real revocation —
// the cookie alone dying would leave the token valid) and clear the
// cookie. A store error is a 503 with the cookie kept, as in
// SignoutEverywhere.
func (auth *Auth) Signout(
	response http.ResponseWriter, request *http.Request,
) {
	if auth.pathRouted(response, request) {
		return
	}
	if !auth.acceptsForm(response, request) {
		return
	}
	if err := auth.sessions.TrySignOut(response, request); err != nil {
		auth.logError("rastrillo/auth: sign out", err)
		http.Error(response, "Could not sign you out. Try again.",
			http.StatusServiceUnavailable)
		return
	}
	// A destination left by an unfinished sign-in is the last person's
	// page, not the next one's.
	if _, err := request.Cookie(auth.returnCookie()); err == nil {
		auth.clearCookie(response, auth.returnCookie())
	}
	auth.redirect(response, request, auth.cfg.SigninPath)
}
