package sessions_test

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"amadan.net/rastrillo/rastrillo/internal/latebody"
	"amadan.net/rastrillo/rastrillo/sessions"
)

// An app has one connection that writes, and a store reads through it
// unless it was given another. A handler that began a transaction before it
// read the form held the connection its second look was waiting for.
func TestAFormReadInsideATransactionDoesNotHang(t *testing.T) {
	sessions.LookWithin(t, 50*time.Millisecond)
	store, database := newTestSessions(t, nil)
	database.SetMaxOpenConns(1)
	request := httptest.NewRequest(http.MethodPost, latebody.Origin+"/",
		strings.NewReader("title=hello"))
	request.Header.Set("Content-Type", latebody.Form)
	request.AddCookie(latebody.SignIn(t, store, "ana"))
	store.Require(http.HandlerFunc(func(
		_ http.ResponseWriter, request *http.Request,
	) {
		open, err := database.Begin()
		if err != nil {
			t.Fatal(err)
		}
		defer open.Rollback()
		parsed := make(chan error, 1)
		go func() { parsed <- request.ParseForm() }()
		select {
		case err = <-parsed:
		case <-time.After(10 * time.Second):
			t.Fatal("ParseForm still waits for the transaction's connection")
		}
		if err == nil || errors.Is(err, sessions.ErrEnded) {
			t.Errorf("ParseForm says %v, want an error that is not ErrEnded",
				err)
		}
	})).ServeHTTP(httptest.NewRecorder(), request)
}

// The person did not sign out because the database went away.
func TestADatabaseThatFailsSignsNobodyOut(t *testing.T) {
	store, database := newTestSessions(t, nil)
	request := latebody.PostUntil(latebody.SignIn(t, store, "ana"),
		latebody.Form, "title=hello", func() { database.Close() })
	store.Require(http.HandlerFunc(func(
		_ http.ResponseWriter, request *http.Request,
	) {
		parsed := request.ParseForm()
		for what, err := range map[string]error{"ParseForm": parsed,
			"StillSignedIn": sessions.StillSignedIn(request)} {
			if err == nil || errors.Is(err, sessions.ErrEnded) {
				t.Errorf("%s says %v, want an error that is not ErrEnded",
					what, err)
			}
		}
		if _, ok := sessions.Current(request); ok {
			t.Error("signed in, though nobody could look")
		}
	})).ServeHTTP(httptest.NewRecorder(), request)
}
