package auth

import (
	"net/http"
	"net/url"

	"amadan.net/rastrillo/rastrillo/basepath"
)

// refuseSession sends a page request to the sign-in page with a
// return_to naming the page that was asked for, plus query,
// sessions.StepUp's, when a stale session needs step-up, and answers
// anything else 403. The same shape as sessions.refuse, so a page
// guarded through auth and one guarded through sessions send a visitor
// back the same way.
func (auth *Auth) refuseSession(
	response http.ResponseWriter, request *http.Request, query string,
) {
	page := request.Method == http.MethodGet ||
		request.Method == http.MethodHead
	if page && basepath.OnDirectHost(request) {
		// As sessions.refuse does: the direct host carries no session
		// (spec §7.3) and SigninPath answers 404 there, so the reader
		// goes to the product path, where the hub's session lives.
		if basepath.PlatformCall(request) {
			// The wake check's client follows redirects, and an https
			// product URL on a plain socket fails the wake.
			http.Error(response, "signed out", http.StatusForbidden)
			return
		}
		auth.redirect(response, request, basepath.ProductURL(request))
		return
	}
	if page {
		to := auth.cfg.SigninPath + "?return_to=" +
			url.QueryEscape(request.URL.RequestURI())
		if query != "" {
			to += "&" + query
		}
		auth.redirect(response, request, to)
		return
	}
	if query != "" {
		http.Error(response, "re-authentication required",
			http.StatusForbidden)
		return
	}
	http.Error(response, "signed out", http.StatusForbidden)
}
