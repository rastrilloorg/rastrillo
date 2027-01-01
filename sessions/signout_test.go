package sessions_test

import (
	"database/sql"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5/middleware"

	"amadan.net/rastrillo/rastrillo/dialect"
)

// keepRows makes the database refuse every delete of a session.
func keepRows(t *testing.T, database *sql.DB) {
	t.Helper()
	on, err := dialect.Of(database)
	if err != nil {
		t.Fatal(err)
	}
	for _, statement := range map[dialect.Dialect][]string{
		dialect.SQLite: {`CREATE TRIGGER keep BEFORE DELETE ON {sessions}
			BEGIN SELECT RAISE(ABORT, 'not now'); END`},
		dialect.MySQL: {`CREATE TRIGGER keep BEFORE DELETE ON {sessions}
			FOR EACH ROW SIGNAL SQLSTATE '45000'`},
		dialect.Postgres: {`CREATE FUNCTION refuse() RETURNS trigger
			LANGUAGE plpgsql AS 'BEGIN RAISE ''not now''; END'`,
			`CREATE TRIGGER keep BEFORE DELETE ON {sessions}
			FOR EACH ROW EXECUTE FUNCTION refuse()`},
	}[on] {
		if _, err := database.Exec(on.SQL(statement)); err != nil {
			t.Fatal(err)
		}
	}
}

// allowDeletes ends keepRows.
func allowDeletes(t *testing.T, database *sql.DB) {
	t.Helper()
	drop := "DROP TRIGGER keep"
	if on, _ := dialect.Of(database); on == dialect.Postgres {
		drop += on.SQL(" ON {sessions}")
	}
	if _, err := database.Exec(drop); err != nil {
		t.Fatal(err)
	}
}

// Served for real, because the app goes on to its own answer after
// SignOut and only the wire shows which of the two the browser gets.
func TestASignOutThatEndsNothingIsNotReportedAsDone(t *testing.T) {
	store, database := newTestSessions(t, nil)
	session := signedIn(t, store)
	keepRows(t, database)
	for name, answer := range map[string]http.HandlerFunc{
		"redirects": func(
			response http.ResponseWriter, request *http.Request,
		) {
			http.Redirect(response, request, "/signin", http.StatusSeeOther)
		},
		"writes a page": func(response http.ResponseWriter, _ *http.Request) {
			_, _ = response.Write([]byte("You are signed out."))
		},
	} {
		status, header, body := post(t, session,
			func(response http.ResponseWriter, request *http.Request) {
				store.SignOut(response, request)
				answer(response, request)
			})
		if status != http.StatusServiceUnavailable ||
			body != "Could not sign you out. Try again.\n" {
			t.Errorf("an app that %s: got %d %q, want a 503 that says so",
				name, status, body)
		}
		if header.Get("Set-Cookie") != "" || header.Get("Location") != "" {
			t.Errorf("an app that %s: the answer carries %v; want the "+
				"cookie kept and no redirect", name, header)
		}
	}
	if _, ok := store.From(withSession(session)); !ok {
		t.Error("the session is gone, so nothing failed here")
	}
}

// Compression takes away the length that drops the caller's own answer,
// so here it follows the failure. This is why SignOut tells a caller that
// answers afterwards to use TrySignOut.
func TestACompressedSignOutFailureIsFollowedByTheCallersPage(t *testing.T) {
	store, database := newTestSessions(t, nil)
	session := signedIn(t, store)
	keepRows(t, database)
	signOut := http.HandlerFunc(
		func(response http.ResponseWriter, request *http.Request) {
			store.SignOut(response, request)
			http.SetCookie(response, &http.Cookie{Name: "seen", Value: "1"})
			_, _ = response.Write([]byte("You are signed out."))
		})
	status, header, body := post(t, session,
		middleware.Compress(5)(signOut).ServeHTTP)
	if status != http.StatusServiceUnavailable ||
		header.Get("Set-Cookie") != "" {
		t.Errorf("got %d %v, want a 503 that keeps the cookie",
			status, header)
	}
	if want := "Could not sign you out. Try again.\n" +
		"You are signed out."; body != want {
		t.Errorf("body = %q, want %q", body, want)
	}
}

func post(
	t *testing.T, cookie *http.Cookie, handler http.HandlerFunc,
) (int, http.Header, string) {
	t.Helper()
	server := httptest.NewServer(handler)
	defer server.Close()
	request, err := http.NewRequest("POST", server.URL, nil)
	if err != nil {
		t.Fatal(err)
	}
	request.AddCookie(cookie)
	response, err := http.DefaultTransport.RoundTrip(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	var body strings.Builder
	if _, err := io.Copy(&body, response.Body); err != nil {
		t.Fatal(err)
	}
	return response.StatusCode, response.Header, body.String()
}

// TrySignOut leaves the answer to its caller, for an app with an error
// page of its own.
func TestTrySignOutReportsTheFailureAndWritesNothing(t *testing.T) {
	store, database := newTestSessions(t, nil)
	session := signedIn(t, store)
	keepRows(t, database)
	recorder := httptest.NewRecorder()
	if err := store.TrySignOut(recorder, withSession(session)); err == nil {
		t.Error("TrySignOut = nil when the session could not be ended")
	}
	if len(recorder.Header()) != 0 || recorder.Body.Len() != 0 {
		t.Errorf("TrySignOut wrote %v %q", recorder.Header(), recorder.Body)
	}
	allowDeletes(t, database)
	if err := store.TrySignOut(recorder, withSession(session)); err != nil {
		t.Fatal(err)
	}
	if _, ok := store.From(withSession(session)); ok {
		t.Error("the session still signs in")
	}
	if cookieFrom(t, recorder, store.CookieName()).MaxAge >= 0 {
		t.Error("the cookie was not cleared")
	}
}
