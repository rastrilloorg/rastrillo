// Package latebody posts requests whose session ends while their body is
// still arriving, for tests of what the server then does.
package latebody

import (
	"context"
	"database/sql"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"amadan.net/rastrillo/rastrillo/db"
	"amadan.net/rastrillo/rastrillo/migrate"
	"amadan.net/rastrillo/rastrillo/sessions"
)

// Origin is the origin of the stores and requests made here.
const Origin = "http://app.test"

// Form is the content type of an ordinary form.
const Form = "application/x-www-form-urlencoded"

// body calls end once, just before it hands over its last byte.
type body struct {
	rest string
	end  func()
}

// New is a body of text that calls end just before its last byte.
func New(text string, end func()) io.ReadCloser {
	return &body{rest: text, end: end}
}

func (late *body) Read(into []byte) (int, error) {
	if late.rest == "" {
		return 0, io.EOF
	}
	if len(late.rest) > 1 {
		into = into[:min(len(into), len(late.rest)-1)]
	} else {
		late.end()
	}
	count := copy(into, late.rest)
	late.rest = late.rest[count:]
	return count, nil
}

func (late *body) Close() error { return nil }

// Store is a session store on a database of its own.
func Store(t testing.TB) *sessions.Sessions {
	t.Helper()
	store, _ := Open(t)
	return store
}

// Open is Store with its database, for a test that breaks it.
func Open(t testing.TB) (*sessions.Sessions, *sql.DB) {
	t.Helper()
	file, err := db.Open(filepath.Join(t.TempDir(), "sessions.db"), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { file.Close() })
	_, err = migrate.Apply(context.Background(), file, sessions.Schema)
	if err != nil {
		t.Fatal(err)
	}
	store, err := sessions.New(
		sessions.Config{DB: file.Writer(), Origin: Origin})
	if err != nil {
		t.Fatal(err)
	}
	return store, file.Writer()
}

// SignIn is the cookie of a new session.
func SignIn(
	t testing.TB, store *sessions.Sessions, subject string,
) *http.Cookie {
	t.Helper()
	token, err := store.Mint(sessions.Session{Subject: subject})
	if err != nil {
		t.Fatal(err)
	}
	return &http.Cookie{Name: store.CookieName(), Value: token}
}

// Post is a request with cookie, whose person is signed out everywhere
// just before the last byte of text arrives.
func Post(
	t testing.TB, store *sessions.Sessions, cookie *http.Cookie,
	contentType, text string,
) *http.Request {
	t.Helper()
	request := httptest.NewRequest(http.MethodPost, Origin+"/", nil)
	request.AddCookie(cookie)
	session, ok := store.From(request)
	if !ok {
		t.Fatal("the cookie is not signed in to begin with")
	}
	return PostUntil(cookie, contentType, text, func() {
		if _, err := store.RevokeAll(session.Subject); err != nil {
			t.Error(err)
		}
	})
}

// PostUntil is a request with cookie that calls end just before the last
// byte of text arrives.
func PostUntil(
	cookie *http.Cookie, contentType, text string, end func(),
) *http.Request {
	request := httptest.NewRequest(http.MethodPost, Origin+"/", nil)
	request.AddCookie(cookie)
	request.Header.Set("Content-Type", contentType)
	request.ContentLength = int64(len(text))
	request.Body = New(text, end)
	return request
}
