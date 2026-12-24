package signin

import (
	"bytes"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"amadan.net/rastrillo/rastrillo/internal/latebody"
	"amadan.net/rastrillo/rastrillo/sessions"
)

// The database goes away while the form arrives. Nobody has signed out, so
// the person is asked to try again, and the database is not asked twice.
func TestAFormIsNotSentToSignInWhenNobodyCouldLook(t *testing.T) {
	for kind, form := range map[string]string{
		latebody.Form: "passphrase=" + strings.Repeat("a", passphraseMin),
		// Its reader stops at the last boundary, before the body's end.
		"multipart/form-data; boundary=edge": "--edge\r\n" +
			"Content-Disposition: form-data; name=\"passphrase\"\r\n\r\n" +
			strings.Repeat("a", passphraseMin) + "\r\n--edge--\r\n",
	} {
		var logs bytes.Buffer
		database := schema.Open(t)
		store, err := sessions.New(sessions.Config{
			DB: database, Origin: testOrigin,
			Logger: slog.New(slog.NewTextHandler(&logs, nil))})
		if err != nil {
			t.Fatal(err)
		}
		test, _ := viewRig(t, func(config *Config) { config.Sessions = store })
		request := latebody.PostUntil(test.linkSession(), kind, form,
			func() { database.Close() })
		request.Body = io.NopCloser(io.MultiReader(request.Body,
			strings.NewReader("\r\n")))
		answer := httptest.NewRecorder()
		store.Middleware(http.HandlerFunc(test.signins.AddPassphrase)).
			ServeHTTP(answer, request)
		if answer.Code != http.StatusInternalServerError ||
			!strings.Contains(answer.Body.String(), "Please try again.") {
			t.Errorf("%s: answered %d %q, want 500 and to try again",
				kind, answer.Code, answer.Body)
		}
		if looks := strings.Count(logs.String(), "\n"); looks != 1 {
			t.Errorf("%s: %d failed looks logged, want 1:\n%s",
				kind, looks, &logs)
		}
	}
}
