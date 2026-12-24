package auth

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"amadan.net/rastrillo/rastrillo/sessions"
)

// A person who asks to sign out and stays signed in has to be told so.
func TestSignoutSaysWhenTheSessionCouldNotBeEnded(t *testing.T) {
	auth, _ := newTestAuth(t, nil)
	token, err := auth.sessions.Mint(
		sessions.Session{Subject: "ana@example.com"})
	if err != nil {
		t.Fatal(err)
	}
	_, err = auth.cfg.DB.Exec(`CREATE TRIGGER keep BEFORE DELETE
		ON sessions BEGIN SELECT RAISE(ABORT, 'not now'); END`)
	if err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest("POST", "http://app.test/signout", nil)
	request.Header.Set("Sec-Fetch-Site", "same-origin")
	request.AddCookie(&http.Cookie{Name: auth.SessionCookie(), Value: token})
	recorder := httptest.NewRecorder()
	auth.Signout(recorder, request)
	if recorder.Code != http.StatusServiceUnavailable ||
		recorder.Header().Get("Set-Cookie") != "" {
		t.Errorf("got %d %v, want 503 with the cookie kept",
			recorder.Code, recorder.Header())
	}
}
