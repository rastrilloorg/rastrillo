package sessions_test

import (
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"amadan.net/rastrillo/rastrillo/sessions"
)

// Which of two cookies with one name a browser keeps depends on their
// order, and a proxy may change it: the person would be signed out by the
// answer that signed them in.
func TestSigningInOverADeadCookieSendsOneSessionCookie(t *testing.T) {
	store, _ := newTestSessions(t, nil)
	handler := store.Middleware(http.HandlerFunc(
		func(response http.ResponseWriter, request *http.Request) {
			http.SetCookie(response,
				&http.Cookie{Name: store.CookieName() + "_x", Value: "kept"})
			err := store.SignIn(response, request,
				sessions.Session{Subject: "7"})
			if err != nil {
				t.Error(err)
			}
		}))
	recorder := httptest.NewRecorder()
	dead := &http.Cookie{Name: store.CookieName(), Value: "dead"}
	handler.ServeHTTP(recorder, withSession(dead))
	var sent, others []string
	for _, line := range recorder.Header().Values("Set-Cookie") {
		if strings.HasPrefix(line, store.CookieName()+"=") {
			sent = append(sent, line)
		} else {
			others = append(others, line)
		}
	}
	if len(sent) != 1 || len(others) != 1 {
		t.Fatalf("sent %q and %q, want one session cookie beside the app's",
			sent, others)
	}
	signedIn := cookieFrom(t, recorder, store.CookieName())
	if _, ok := store.From(withSession(signedIn)); !ok {
		t.Errorf("the one cookie, %q, does not sign in", sent[0])
	}
}

// A browser keeps a cookie for each path and domain, so one with our name
// at another is not ours to drop. An app that moved its cookie clears the
// old one that way.
func TestSigningInKeepsACookieOfAnotherPathOrDomain(t *testing.T) {
	store, _ := newTestSessions(t, nil)
	name := store.CookieName()
	kept := []*http.Cookie{
		{Name: name, Path: "/old", MaxAge: -1},
		{Name: name, Path: "/", Domain: "example.com", MaxAge: -1},
		{Name: name, MaxAge: -1},
	}
	recorder := httptest.NewRecorder()
	for _, cookie := range kept {
		http.SetCookie(recorder, cookie)
	}
	want := slices.Clone(recorder.Header().Values("Set-Cookie"))
	http.SetCookie(recorder, &http.Cookie{Name: name, Path: "/", MaxAge: -1})
	err := store.SignIn(recorder, httptest.NewRequest("POST", "/", nil),
		sessions.Session{Subject: "7"})
	if err != nil {
		t.Fatal(err)
	}
	sent := recorder.Header().Values("Set-Cookie")
	if len(sent) != len(want)+1 || !slices.Equal(sent[:len(want)], want) {
		t.Errorf("sent %q, want %q and the new session", sent, want)
	}
}
