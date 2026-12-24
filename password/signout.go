package password

import "net/http"

// Signout is POST /signout: revoke the session and clear the cookie.
// CSRF is not this package's job — csrf.Protect is mounted app-wide,
// but it lets GET, HEAD and OPTIONS through, so a GET-mounted Signout
// would escape it entirely; POST only, enforced here rather than by
// mount-pattern convention. A session that cannot be ended is a 503 with
// the cookie kept, so nobody is told that they are signed out when they
// are not.
func (handlers *Handlers) Signout(
	response http.ResponseWriter, request *http.Request,
) {
	if handlers.pathRouted(response, request) {
		return
	}
	if request.Method != http.MethodPost {
		http.Error(response, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if err := handlers.cfg.Sessions.TrySignOut(response, request); err != nil {
		handlers.cfg.Logger.Error("rastrillo/password: sign out", "err", err)
		http.Error(response, "Could not sign you out. Try again.",
			http.StatusServiceUnavailable)
		return
	}
	http.Redirect(response, request, "/", http.StatusSeeOther)
}
