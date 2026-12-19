package sessions

import (
	"net/http"

	rastrillo "amadan.net/rastrillo/rastrillo"
)

// PageActor is who a page request runs as, given the actor the app's
// ctx factory built. Both routers call it. An actor stamped on the
// request (the API tree's, rastrillo.WithActor) comes first, then the
// factory's, then the signed-in person with Write access, since a
// browser session can do whatever its person can, and otherwise an
// anonymous actor.
//
// An actor that names nobody (no subject, credential or agent) never
// wins, and neither does a session with no Subject. A page request
// comes from outside the app, and the zero Actor is the app itself,
// which op.DefaultPolicy trusts with resources that have no owner
// scope; a partly filled one, such as Access alone, would be trusted
// the same way.
//
// It replaced ActorFrom, which left a visitor with no session as the
// zero Actor. Removing that name makes a gen/router.go generated before
// the change fail to build until rastrillo generate runs again.
func PageActor(
	request *http.Request, built rastrillo.Actor,
) rastrillo.Actor {
	stamped, ok := rastrillo.ActorFromContext(request.Context())
	if ok && namesSomeone(stamped) {
		return stamped
	}
	if namesSomeone(built) {
		return built
	}
	session, ok := Current(request)
	if !ok || session.Subject == "" {
		return rastrillo.Actor{Anonymous: true}
	}
	return rastrillo.Actor{Subject: session.Subject, Access: rastrillo.Write}
}

func namesSomeone(actor rastrillo.Actor) bool {
	return actor.Subject != "" || actor.Credential != "" || actor.Agent != ""
}
