package oauth

import (
	"net/url"

	"amadan.net/rastrillo/rastrillo/sessions"
)

// stepUp is Config.SignIn's page for sess to sign in again and come
// back to returnTo. Where only an emailed link can prove a time
// (sessions.ReauthByLink) it adds force=1, as the freshness gates do, or
// a Keymail sign-in with no auth_time would come straight back here.
func (server *Server) stepUp(sess sessions.Session, returnTo string) string {
	to := server.cfg.SignIn(returnTo, true)
	if !sessions.ReauthByLink(sess) {
		return to
	}
	page, err := url.Parse(to)
	if err != nil {
		return to
	}
	query := page.Query()
	query.Set("force", "1")
	page.RawQuery = query.Encode()
	return page.String()
}
