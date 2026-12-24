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

// Remember records on the request whether origin is https. It changes the
// request it is given, not a copy: the server deletes the temporary files
// of an upload through its own request, and middleware outside this one
// reads the matched route from its own.
func Remember(request *http.Request, origin string) {
	if !strings.HasPrefix(origin, "https://") {
		return
	}
	*request = *request.WithContext(
		context.WithValue(request.Context(), httpsKey{}, true))
}

// HTTPS reports whether the browser reaches the app over https. Without
// a remembered origin it goes by the request itself, as the locale and
// colour-scheme cookies do.
func HTTPS(request *http.Request) bool {
	return request.Context().Value(httpsKey{}) != nil ||
		request.TLS != nil ||
		request.Header.Get("X-Forwarded-Proto") == "https"
}
