package password_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"amadan.net/rastrillo/rastrillo/db"
	"amadan.net/rastrillo/rastrillo/migrate"
	"amadan.net/rastrillo/rastrillo/password"
	"amadan.net/rastrillo/rastrillo/sessions"
)

// A person who asks to sign out and stays signed in has to be told so.
func TestSignoutSaysWhenTheSessionCouldNotBeEnded(t *testing.T) {
	database, err := db.Open(filepath.Join(t.TempDir(), "s.db"), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = database.Close() })
	_, err = migrate.Apply(context.Background(), database, sessions.Schema)
	if err != nil {
		t.Fatal(err)
	}
	store, err := sessions.New(sessions.Config{
		DB: database.Writer(), Origin: "http://app.test"})
	if err != nil {
		t.Fatal(err)
	}
	env := newTestEnv(t, func(cfg *password.Config) { cfg.Sessions = store })
	token, err := store.Mint(sessions.Session{Subject: "7"})
	if err != nil {
		t.Fatal(err)
	}
	_, err = database.Writer().Exec(`CREATE TRIGGER keep BEFORE DELETE
		ON sessions BEGIN SELECT RAISE(ABORT, 'not now'); END`)
	if err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest("POST", "http://app.test/signout", nil)
	request.AddCookie(&http.Cookie{Name: store.CookieName(), Value: token})
	recorder := httptest.NewRecorder()
	env.h.Signout(recorder, request)
	if recorder.Code != http.StatusServiceUnavailable ||
		recorder.Header().Get("Set-Cookie") != "" {
		t.Errorf("got %d %v, want 503 with the cookie kept",
			recorder.Code, recorder.Header())
	}
}
