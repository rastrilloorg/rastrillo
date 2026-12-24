package sessions_test

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"amadan.net/rastrillo/rastrillo"
	"amadan.net/rastrillo/rastrillo/internal/latebody"
	_ "amadan.net/rastrillo/rastrillo/locales/en" // what an app starts with
)

const cacheControl = "Cache-Control"

// storedApp is a whole app: rastrillo.Handler around routes that each
// choose, or do not choose, how their answer is stored.
func storedApp(t *testing.T) http.Handler {
	t.Helper()
	file := filepath.Join(t.TempDir(), "report.txt")
	if err := os.WriteFile(file, []byte("a report"), 0o600); err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	for path, answer := range map[string]http.HandlerFunc{
		"/page": func(response http.ResponseWriter, _ *http.Request) {
			io.WriteString(response, "a page")
		},
		"/silent": func(http.ResponseWriter, *http.Request) {},
		"/file": func(response http.ResponseWriter, request *http.Request) {
			http.ServeFile(response, request, file)
		},
		"/crash": func(http.ResponseWriter, *http.Request) { panic("bug") },
		"/chosen": func(response http.ResponseWriter, _ *http.Request) {
			response.Header().Set(cacheControl, "private, max-age=60")
			io.WriteString(response, "a page")
		},
		"/none": func(response http.ResponseWriter, _ *http.Request) {
			response.Header()[cacheControl] = nil
			io.WriteString(response, "a page")
		},
		"/cookie": func(response http.ResponseWriter, _ *http.Request) {
			http.SetCookie(response, &http.Cookie{Name: "seen", Value: "1"})
			http.Redirect(response, &http.Request{}, "/page",
				http.StatusSeeOther)
		},
		"/flushed": func(response http.ResponseWriter, _ *http.Request) {
			http.NewResponseController(response).Flush()
		},
	} {
		mux.HandleFunc(path, answer)
	}
	handler, done, err := rastrillo.Handler(rastrillo.Options{Mux: mux,
		Logger: slog.New(slog.DiscardHandler)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { done() })
	return handler
}

// Without a Cache-Control a browser may keep a page and show it to the
// next person at that machine, after the first one signed out.
func TestAnAnswerThatMayBePersonalIsNotStored(t *testing.T) {
	app, store := storedApp(t), latebody.Store(t)
	cookie := latebody.SignIn(t, store, "ana")
	for _, row := range []struct{ path, signedIn, signedOut string }{
		{"/page", "no-store", ""},
		{"/silent", "no-store", ""},
		{"/file", "no-store", ""},
		{"/flushed", "no-store", ""},
		{"/crash", "no-store", ""},
		{"/missing", "no-store", ""},
		{"/cookie", "no-store", "no-store"},
		{"/chosen", "private, max-age=60", "private, max-age=60"},
		{"/none", "", ""},
	} {
		request := httptest.NewRequest(http.MethodGet,
			latebody.Origin+row.path, nil)
		if got := cacheControlOf(app, request); got != row.signedOut {
			t.Errorf("%s without a session: Cache-Control %q, want %q",
				row.path, got, row.signedOut)
		}
		request.AddCookie(cookie)
		if got := cacheControlOf(app, request); got != row.signedIn {
			t.Errorf("%s with a session: Cache-Control %q, want %q",
				row.path, got, row.signedIn)
		}
	}
}

func cacheControlOf(app http.Handler, request *http.Request) string {
	response := httptest.NewRecorder()
	app.ServeHTTP(response, request)
	return response.Result().Header.Get(cacheControl)
}

// A hub names its own session cookie.
func TestASignedSessionsPageIsNotStored(t *testing.T) {
	pair := newPair(t)
	request := httptest.NewRequest(http.MethodGet, origin+"/page", nil)
	request.AddCookie(pair.signIn(t, "u1"))
	if got := cacheControlOf(storedApp(t), request); got != "no-store" {
		t.Errorf("Cache-Control %q, want no-store", got)
	}
}

// An Early Hints answer goes out before the page's own header is decided,
// so what that header holds is still to be looked at.
func TestEarlyHintsLeaveTheChoiceOpen(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(response http.ResponseWriter, _ *http.Request) {
		response.WriteHeader(http.StatusEarlyHints)
		http.SetCookie(response, &http.Cookie{Name: "seen", Value: "1"})
		response.WriteHeader(http.StatusOK)
	})
	app, done, err := rastrillo.Handler(rastrillo.Options{Mux: mux})
	if err != nil {
		t.Fatal(err)
	}
	defer done()
	server := httptest.NewServer(app)
	defer server.Close()
	answer, err := http.Get(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	answer.Body.Close()
	if got := answer.Header.Get(cacheControl); got != "no-store" {
		t.Errorf("Cache-Control %q, want no-store", got)
	}
}
