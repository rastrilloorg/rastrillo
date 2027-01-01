package sessions_test

import (
	"database/sql"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"amadan.net/rastrillo/rastrillo/internal/servertest"
	"amadan.net/rastrillo/rastrillo/sessions"
)

func uncounted(t *testing.T, why error) *sessions.Sessions {
	t.Helper()
	database := servertest.OpenUncounted(t, why, nil)
	for _, each := range sessions.Schema.All() {
		if _, err := database.Exec(each.SQL); err != nil {
			t.Fatal(err)
		}
	}
	store, err := sessions.New(sessions.Config{DB: database,
		Origin: "http://app.test"})
	if err != nil {
		t.Fatal(err)
	}
	return store
}

func signsIn(
	t *testing.T, store *sessions.Sessions, subject string,
) *http.Request {
	t.Helper()
	recorder := httptest.NewRecorder()
	err := store.SignIn(recorder, httptest.NewRequest("POST", "/", nil),
		sessions.Session{Subject: subject, Method: "password"})
	if err != nil {
		t.Fatalf("SignIn: %v", err)
	}
	return withSession(cookieFrom(t, recorder, store.CookieName()))
}

// An app on SQLite may have a driver of its own, and none of these ever
// needed one that counts. Only the last two say how many there were, and
// so say that they do not know, unless the driver's reason is that there
// is nothing to count.
func TestSQLiteNeedsNoCount(t *testing.T) {
	unknown := errors.New("no count")
	for _, why := range []error{sql.ErrNoRows, unknown} {
		store := uncounted(t, why)
		left := func(subject string, want int) {
			t.Helper()
			list, err := store.List(subject)
			if err != nil || len(list) != want {
				t.Errorf("%s has %d sessions, %v, want %d", subject,
					len(list), err, want)
			}
		}
		signsIn(t, store, "bo")
		first := signsIn(t, store, "ana")
		signsIn(t, store, "ana")
		kept := signsIn(t, store, "ana")
		if err := store.TrySignOut(
			httptest.NewRecorder(), first); err != nil {
			t.Errorf("TrySignOut: %v", err)
		}
		left("ana", 2)
		_, err := store.RevokeOthers(kept, "ana")
		if errors.Is(err, unknown) != (why == unknown) ||
			err != nil && why != unknown {
			t.Errorf("RevokeOthers: %v", err)
		}
		left("ana", 1)
		list, _ := store.List("ana")
		if hash, _ := store.Hash(kept); len(list) != 1 ||
			list[0].Hash != hash {
			t.Error("the one that is left is not the one that asked")
		}
		signsIn(t, store, "ana")
		_, err = store.RevokeAll("ana")
		if errors.Is(err, unknown) != (why == unknown) ||
			err != nil && why != unknown {
			t.Errorf("RevokeAll: %v", err)
		}
		left("ana", 0)
		left("bo", 1)
	}
}
