package flash_test

import (
	"crypto/tls"
	"net/http"
	"net/http/httptest"
	"testing"

	"amadan.net/rastrillo/rastrillo/csrf"
	"amadan.net/rastrillo/rastrillo/flash"
)

// bothCookies are the cookie Set writes and the one Take clears it with,
// for a GET that wrap and prepare have had their turn with.
func bothCookies(
	t *testing.T, wrap func(http.Handler) http.Handler,
	prepare func(*http.Request),
) []*http.Cookie {
	t.Helper()
	request := httptest.NewRequest("GET", "/", nil)
	request.AddCookie(&http.Cookie{Name: "rastrillo_flash", Value: "eAB5"})
	prepare(request)
	recorder := httptest.NewRecorder()
	wrap(http.HandlerFunc(
		func(response http.ResponseWriter, request *http.Request) {
			flash.Set(response, request, "notice", "Saved.")
			if _, ok := flash.Take(response, request); !ok {
				t.Error("Take found no flash")
			}
		})).ServeHTTP(recorder, request)
	cookies := recorder.Result().Cookies()
	if len(cookies) != 2 {
		t.Fatalf("got %d cookies, want the one set and the one cleared",
			len(cookies))
	}
	return cookies
}

func unwrapped(next http.Handler) http.Handler { return next }

// Without Secure the browser would also send the notice over plain http,
// and take one from there.
func TestTheCookieIsSecureWhenTheAppIsServedOverHTTPS(t *testing.T) {
	plain := func(*http.Request) {}
	for name, app := range map[string]struct {
		wrap    func(http.Handler) http.Handler
		prepare func(*http.Request)
		want    bool
	}{
		"https origin": {csrf.Protect("https://a.test"), plain, true},
		"http origin":  {csrf.Protect("http://a.test"), plain, false},
		"no origin":    {unwrapped, plain, false},
		"no origin, over TLS": {unwrapped, func(request *http.Request) {
			request.TLS = &tls.ConnectionState{}
		}, true},
		"no origin, behind a TLS proxy": {unwrapped,
			func(request *http.Request) {
				request.Header.Set("X-Forwarded-Proto", "https")
			}, true},
	} {
		cookies := bothCookies(t, app.wrap, app.prepare)
		for at, step := range []string{"set", "cleared"} {
			if cookies[at].Secure != app.want {
				t.Errorf("%s: the cookie was %s with Secure %v, want %v",
					name, step, cookies[at].Secure, app.want)
			}
		}
	}
}
