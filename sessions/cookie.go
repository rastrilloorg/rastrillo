package sessions

import (
	"net/http"
	"slices"

	"amadan.net/rastrillo/rastrillo/internal/sessioncookie"
)

// named tells rastrillo.Handler the cookie's name, by which it knows an
// answer that must not be stored.
func named(store *Sessions) *Sessions {
	sessioncookie.Read(store.CookieName())
	return store
}

// setCookie replaces a session cookie already on the response, such as
// the one Middleware clears a dead session with before a handler signs
// the person in. Two would leave the browser to choose.
func (store *Sessions) setCookie(
	response http.ResponseWriter, value string, maxAge int,
) {
	header, name := response.Header(), store.CookieName()
	header["Set-Cookie"] = slices.DeleteFunc(header["Set-Cookie"],
		func(line string) bool { return replaces(line, name) })
	http.SetCookie(response, &http.Cookie{
		Name: name, Value: value, Path: "/",
		MaxAge: maxAge, HttpOnly: true,
		SameSite: http.SameSiteLaxMode, Secure: store.secure(),
	})
}

// replaces reports whether a browser would keep only one of line's cookie
// and ours. It keeps a cookie for each path and domain, and one of the
// app's own at another must reach it.
func replaces(line, name string) bool {
	cookie, err := http.ParseSetCookie(line)
	return err == nil && cookie.Name == name &&
		cookie.Path == "/" && cookie.Domain == ""
}

func (store *Sessions) clearCookie(response http.ResponseWriter) {
	store.setCookie(response, "", -1)
}
