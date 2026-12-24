// Package apporigin tells code that sets a cookie, and is given only the
// request, whether the app is served over https.
package apporigin

import (
	"context"
	"net/http"
	"strings"

	"amadan.net/rastrillo/rastrillo/basepath"
)

type httpsKey struct{}

// Serve has next answer the request, telling it when origin is https.
//
// next gets a copy, because middleware outside may read the request while
// next runs. What next finds out about the request is handed back at the
// end: the server deletes the temporary files of an upload, and logging
// reads the matched route and the form, through the request they passed
// in.
func Serve(
	next http.Handler, origin string,
	response http.ResponseWriter, request *http.Request,
) {
	if !strings.HasPrefix(origin, "https://") {
		next.ServeHTTP(response, request)
		return
	}
	known := request.WithContext(
		context.WithValue(request.Context(), httpsKey{}, true))
	defer func() {
		request.Pattern = known.Pattern
		request.Form, request.PostForm = known.Form, known.PostForm
		request.MultipartForm = known.MultipartForm
	}()
	next.ServeHTTP(response, known)
}

// HTTPS reports whether the browser reaches the app over https. It goes
// by the origin the app gave csrf.Protect or basepath, and without one by
// the request itself, as the locale and colour-scheme cookies do.
func HTTPS(request *http.Request) bool {
	return request.Context().Value(httpsKey{}) != nil ||
		strings.HasPrefix(basepath.PublicOrigin(request), "https://") ||
		request.TLS != nil ||
		request.Header.Get("X-Forwarded-Proto") == "https"
}
