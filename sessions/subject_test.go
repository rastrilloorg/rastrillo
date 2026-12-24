package sessions_test

import (
	"database/sql"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"amadan.net/rastrillo/rastrillo/sessions"
)

// An app that loses the id on the way to SignIn would otherwise put
// everyone it happens to in one account.
func TestSigningInWithAnEmptySubjectIsRefused(t *testing.T) {
	store, database := newTestSessions(t, nil)
	before := signedIn(t, store)
	recorder := httptest.NewRecorder()
	err := store.SignIn(recorder, withSession(before),
		sessions.Session{Method: "password"})
	if !errors.Is(err, sessions.ErrNoSubject) {
		t.Errorf("SignIn = %v, want ErrNoSubject", err)
	}
	if len(recorder.Result().Cookies()) != 0 {
		t.Error("the refused sign-in set a cookie")
	}
	if _, ok := store.From(withSession(before)); !ok {
		t.Error("the refused sign-in ended the session already there")
	}
	token, err := store.Mint(sessions.Session{Method: "vault"})
	if !errors.Is(err, sessions.ErrNoSubject) || token != "" {
		t.Errorf("Mint = %q, %v, want ErrNoSubject", token, err)
	}
	var rows int
	err = database.QueryRow("SELECT count(*) FROM sessions").Scan(&rows)
	if err != nil || rows != 1 {
		t.Errorf("%d sessions stored (%v), want the first one alone",
			rows, err)
	}
}

// nobody stores a live session with an empty subject and returns its cookie.
func nobody(
	t *testing.T, store *sessions.Sessions, database *sql.DB,
) *http.Cookie {
	t.Helper()
	now := time.Now().UTC()
	_, err := database.Exec(`INSERT INTO sessions
		(token_hash, subject, created_at, expires_at) VALUES (?, '', ?, ?)`,
		sessions.HashToken("nobody"), now.Format(time.RFC3339),
		now.Add(time.Hour).Format(time.RFC3339))
	if err != nil {
		t.Fatal(err)
	}
	return &http.Cookie{Name: store.CookieName(), Value: "nobody"}
}

// A row like this can be left from before the refusal, or come from the
// app's own SQL.
func TestAStoredSessionWithAnEmptySubjectIsSignedOut(t *testing.T) {
	store, database := newTestSessions(t, nil)
	cookie := nobody(t, store, database)
	if session, ok := store.From(withSession(cookie)); ok {
		t.Errorf("From = %+v, want nobody signed in", session)
	}
	recorder := httptest.NewRecorder()
	_, adopted := store.Adopt(recorder, withSession(cookie), "nobody")
	if adopted || len(recorder.Result().Cookies()) != 0 {
		t.Error("Adopt took the session")
	}
	recorder = httptest.NewRecorder()
	store.Require(http.HandlerFunc(
		func(http.ResponseWriter, *http.Request) {
			t.Error("Require let the session through")
		})).ServeHTTP(recorder, withSession(cookie))
	if cookieFrom(t, recorder, store.CookieName()).MaxAge >= 0 {
		t.Error("the cookie was not cleared")
	}
}

// Signed out means that nothing can be made from the row either, and that
// no page shows it as someone's session.
func TestAStoredSessionWithAnEmptySubjectIsNotCopiedOrListed(t *testing.T) {
	store, database := newTestSessions(t, nil)
	cookie := nobody(t, store, database)
	token, err := store.MintFor(withSession(cookie), sessions.Session{})
	if !errors.Is(err, sessions.ErrNoParent) || token != "" {
		t.Errorf("MintFor = %q, %v, want ErrNoParent", token, err)
	}
	var rows int
	err = database.QueryRow("SELECT count(*) FROM sessions").Scan(&rows)
	if err != nil || rows != 1 {
		t.Errorf("%d sessions stored (%v), want no copy", rows, err)
	}
	listed, err := store.List("")
	if err != nil || len(listed) != 0 {
		t.Errorf("List = %+v, %v, want none", listed, err)
	}
}
