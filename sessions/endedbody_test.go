package sessions_test

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"amadan.net/rastrillo/rastrillo/internal/latebody"
	"amadan.net/rastrillo/rastrillo/sessions"
)

// A client chooses how long its body takes. An action that parsed the form
// and went by the session found at the headers wrote for someone who had
// signed out meanwhile.
func TestAFormWhoseSessionEndedMeanwhileIsRefused(t *testing.T) {
	store := latebody.Store(t)
	for name, wrap := range map[string]func(http.Handler) http.Handler{
		"Middleware": store.Middleware,
		"Require":    store.Require,
		"both": func(next http.Handler) http.Handler {
			return store.Middleware(store.Require(next))
		},
	} {
		request := latebody.Post(t, store, latebody.SignIn(t, store, "ana"),
			latebody.Form, "title=hello")
		reached := false
		wrap(http.HandlerFunc(func(
			_ http.ResponseWriter, request *http.Request,
		) {
			reached = true
			if err := request.ParseForm(); err == nil {
				t.Errorf("%s: the form was read as if signed in", name)
			}
			if got := request.PostFormValue("title"); got != "" {
				t.Errorf("%s: title = %q, want nothing", name, got)
			}
			if session, ok := sessions.Current(request); ok {
				t.Errorf("%s: still signed in as %q", name, session.Subject)
			}
		})).ServeHTTP(httptest.NewRecorder(), request)
		if !reached {
			t.Errorf("%s: the handler was not reached", name)
		}
	}
}

// A session that is still good reads its form as before, and a request
// that waited for no body is looked up once.
func TestOnlyABodyIsWaitedFor(t *testing.T) {
	store := latebody.Store(t)
	cookie := latebody.SignIn(t, store, "ana")
	serve := func(request *http.Request, handler http.HandlerFunc) {
		request.AddCookie(cookie)
		store.Require(handler).ServeHTTP(httptest.NewRecorder(), request)
	}
	post := httptest.NewRequest(http.MethodPost, latebody.Origin+"/",
		strings.NewReader("title=hello"))
	post.Header.Set("Content-Type", latebody.Form)
	serve(post, func(_ http.ResponseWriter, request *http.Request) {
		if got := request.PostFormValue("title"); got != "hello" {
			t.Errorf("title = %q, want hello", got)
		}
		if _, ok := sessions.Current(request); !ok {
			t.Error("signed out by reading the form")
		}
	})
	bare := httptest.NewRequest(http.MethodPost, latebody.Origin+"/", nil)
	serve(bare, func(_ http.ResponseWriter, request *http.Request) {
		if _, err := store.RevokeAll("ana"); err != nil {
			t.Fatal(err)
		}
		if _, err := io.ReadAll(request.Body); err != nil {
			t.Errorf("a request without a body was looked up again: %v", err)
		}
		if _, ok := sessions.Current(request); !ok {
			t.Error("a request without a body was looked up again")
		}
	})
}

// A signed cookie lasts 15 minutes and is refreshed at the headers, which
// a body still arriving cannot do. It gets as long again, so that a form
// left open is not lost, and no longer.
func TestASignedCookieMayRunOutWhileTheBodyArrives(t *testing.T) {
	for _, row := range []struct {
		wait time.Duration
		good bool
	}{
		{sessions.SignedLifetime + time.Minute, true},
		{2*sessions.SignedLifetime + time.Minute, false},
	} {
		pair := newPair(t)
		request := httptest.NewRequest(http.MethodPost, origin+"/acme/",
			latebody.New("title=hello", func() {
				pair.now = pair.now.Add(row.wait)
			}))
		request.Header.Set("Content-Type", latebody.Form)
		request.AddCookie(pair.signIn(t, "u1"))
		underSlug(pair.tenant.Require(http.HandlerFunc(func(
			_ http.ResponseWriter, request *http.Request,
		) {
			if err := request.ParseForm(); (err == nil) != row.good {
				t.Errorf("after %v the form reads %v, want it read: %v",
					row.wait, err, row.good)
			}
		}))).ServeHTTP(httptest.NewRecorder(), request)
	}
}
