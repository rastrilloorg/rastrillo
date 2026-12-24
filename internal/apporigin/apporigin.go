// Package apporigin carries what csrf.Protect knows about the app's
// origin to code further in that sets a cookie and is given only the
// request.
package apporigin

import (
	"context"
	"net/http"
	"strings"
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

// HTTPS reports whether the browser reaches the app over https. Without
// a remembered origin it goes by the request itself, as the locale and
// colour-scheme cookies do.
func HTTPS(request *http.Request) bool {
	return request.Context().Value(httpsKey{}) != nil ||
		request.TLS != nil ||
		request.Header.Get("X-Forwarded-Proto") == "https"
}
