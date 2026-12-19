package vault

import (
	"net/http"
	"time"

	"amadan.net/rastrillo/rastrillo/sessions"
)

// defaultEnrolWithin is Handoff.EnrolWithin's default, the age signin
// allows for adding a way in.
const defaultEnrolWithin = 10 * time.Minute

// maxRestoreBytes bounds Restore's form, a token and a return_to, which
// a stranger may post before anyone is known.
const maxRestoreBytes = 16 << 10

// enrolling is the session that may enrol, or false once it has
// answered. The token Enrol mints is a second way back into the
// account that outlives this session's sign-out, so a session proved
// longer ago than EnrolWithin, a stolen one say, is refused as
// sessions.RequireFresh refuses a POST.
func (handoff Handoff) enrolling(
	response http.ResponseWriter, request *http.Request,
) (sessions.Session, bool) {
	session, ok := sessions.Current(request)
	if !ok {
		http.Error(response, "sign in first", http.StatusForbidden)
		return session, false
	}
	within := handoff.EnrolWithin
	if within == 0 {
		within = defaultEnrolWithin
	}
	if !sessions.Fresh(session, within, time.Now()) {
		http.Error(response, "re-authentication required",
			http.StatusForbidden)
		return session, false
	}
	return session, true
}
