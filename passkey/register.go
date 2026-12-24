package passkey

import (
	"net/http"
	"time"

	"amadan.net/rastrillo/rastrillo/sessions"
)

// defaultRegisterWithin is Config.RegisterWithin's default, the same
// ten minutes signin's add pages allow.
const defaultRegisterWithin = 10 * time.Minute

// registrant is the session that may add a passkey, on the request to go
// on with (see current), or false once it has answered. A new passkey
// outlives the session that added it and the ceremony rotates that session
// fresh, at the new key's tier, so a session proved longer ago than
// Config.RegisterWithin, a stolen one say, gets a 401 rather than a
// lasting way in. So does one a passkey opened without user verification:
// it proved only that someone holds a key, and must not mint a verified
// one, as signin's add page holds.
func (handlers *Handlers) registrant(
	response http.ResponseWriter, request *http.Request,
) (*http.Request, sessions.Session, bool) {
	request, session, ok := handlers.current(request)
	if !ok {
		handlers.refuse(response)
		return request, session, false
	}
	within := handlers.cfg.RegisterWithin
	if within == 0 {
		within = defaultRegisterWithin
	}
	if session.Method == MethodUnverified ||
		!sessions.Fresh(session, within, time.Now()) {
		writeJSON(response, http.StatusUnauthorized,
			map[string]string{"error": "re-authentication required"})
		return request, session, false
	}
	return request, session, true
}
