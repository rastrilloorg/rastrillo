package signin

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"amadan.net/rastrillo/rastrillo/auth"
	"amadan.net/rastrillo/rastrillo/internal/latebody"
	"amadan.net/rastrillo/rastrillo/sessions"
)

// postLate is postTo for a person who is signed out everywhere just before
// the end of the form.
func (test *rig) postLate(
	handler http.HandlerFunc, form url.Values, cookie *http.Cookie,
) {
	test.t.Helper()
	store := test.signins.config.Sessions
	store.Middleware(handler).ServeHTTP(httptest.NewRecorder(),
		latebody.Post(test.t, store, cookie, latebody.Form, form.Encode()))
}

func (test *rig) rows(table string) int {
	test.t.Helper()
	var count int
	err := test.database.QueryRow(
		`SELECT COUNT(*) FROM ` + table).Scan(&count)
	if err != nil {
		test.t.Fatal(err)
	}
	return count
}

// A way to sign in outlives the session that added it, so a session that
// has ended may neither add one nor take one away.
func TestAnEndedSessionChangesNoWayToSignIn(t *testing.T) {
	test, _ := viewRig(t, nil)
	test.postLate(test.signins.AddPassphrase,
		url.Values{"passphrase": {adaSecret}}, test.linkSession())
	if rows := test.rows("signin_passphrases"); rows != 0 {
		t.Errorf("%d passphrases added, want none", rows)
	}
	test.setPassphrase(ana, adaSecret)
	test.postLate(test.signins.RemoveWay, url.Values{"way": {"passphrase"}},
		test.signedIn(sessions.Session{Method: "magiclink",
			AuthTime: test.clock.now}))
	if rows := test.rows("signin_passphrases"); rows != 1 {
		t.Errorf("%d passphrases left, want the one that was set", rows)
	}
}

// auth.RequireSession resolves the session itself, so its requests need the
// same second look as those of sessions.Require.
func TestAuthsRequireSessionLooksAgainAfterTheBody(t *testing.T) {
	test := newRig(t, nil)
	request := latebody.Post(t, test.auth.Sessions(), test.authSession(),
		latebody.Form, "title=hello")
	reached := false
	test.auth.RequireSession(http.HandlerFunc(func(
		_ http.ResponseWriter, request *http.Request,
	) {
		reached = true
		if err := request.ParseForm(); err == nil {
			t.Error("the form was read as if signed in")
		}
		if identity, ok := auth.From(request); ok {
			t.Errorf("still signed in as %q", identity.Address)
		}
	})).ServeHTTP(httptest.NewRecorder(), request)
	if !reached {
		t.Error("the handler was not reached")
	}
}
