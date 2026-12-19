package auth

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/keymaildev/signin"
)

// A Keymail server may report no auth_time, and then the person may
// have proved nothing to it for hours: its sign-in says nothing about
// when they last did. Neither freshness gate may read the session as
// just proved, and the step-up they send it to asks for an emailed
// link, because Keymail would answer without a time again.
func TestAKeymailSignInWithNoAuthTimeIsNotFresh(t *testing.T) {
	app, _ := newTestAuth(t, nil)
	cookie := keymailSession(t, app)
	gates := map[string]func(http.Handler) http.Handler{
		"auth.RequireFreshSession": app.RequireFreshSession(10 * time.Minute),
		"sessions.RequireFresh": app.Sessions().RequireFresh(
			10 * time.Minute),
	}
	for name, gate := range gates {
		admitted := false
		guarded := gate(http.HandlerFunc(
			func(http.ResponseWriter, *http.Request) { admitted = true }))
		request := httptest.NewRequest("GET", "http://app.test/settings",
			nil)
		request.AddCookie(cookie)
		response := httptest.NewRecorder()
		guarded.ServeHTTP(response, request)
		if admitted {
			t.Fatalf("%s admitted a Keymail sign-in with no auth_time "+
				"as proved within ten minutes", name)
		}
		to := response.Header().Get("Location")
		if !strings.Contains(to, "reauth=1") ||
			!strings.Contains(to, "force=1") {
			t.Errorf("%s sent the stale session to %q, want reauth=1 "+
				"and force=1", name, to)
		}
	}
}

// keymailSession admits ada through Keymail with no auth_time and
// returns her session cookie.
func keymailSession(t *testing.T, app *Auth) *http.Cookie {
	t.Helper()
	response := httptest.NewRecorder()
	request := httptest.NewRequest("GET", "http://app.test/callback", nil)
	app.Admit(response, request, Identity{
		Address: "ada@example.com", Method: signin.MethodKeymail}, "")
	for _, cookie := range response.Result().Cookies() {
		if cookie.Name == app.SessionCookie() && cookie.Value != "" {
			return cookie
		}
	}
	t.Fatalf("Admit set no session cookie: %d %s", response.Code,
		response.Body)
	return nil
}

// Identity's AuthTime is zero when the way in did not know when the
// person proved themselves, so an app reading it through either
// accessor sees a Keymail sign-in with no auth_time as unknown.
func TestAKeymailSignInWithNoAuthTimeReadsAsUnknown(t *testing.T) {
	app, _ := newTestAuth(t, nil)
	request := httptest.NewRequest("GET", "http://app.test/", nil)
	request.AddCookie(keymailSession(t, app))
	direct, ok := app.SessionFrom(request)
	if !ok || !direct.AuthTime.IsZero() {
		t.Fatalf("SessionFrom = %+v, %v; want a zero AuthTime", direct, ok)
	}
	var guarded Identity
	app.RequireSession(http.HandlerFunc(
		func(_ http.ResponseWriter, request *http.Request) {
			guarded, _ = From(request)
		})).ServeHTTP(httptest.NewRecorder(), request)
	if guarded.Method != signin.MethodKeymail || !guarded.AuthTime.IsZero() {
		t.Fatalf("From = %+v; want a Keymail identity with a zero AuthTime",
			guarded)
	}
}
