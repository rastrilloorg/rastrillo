package sessions_test

import (
	"bytes"
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"amadan.net/rastrillo/rastrillo/internal/latebody"
	"amadan.net/rastrillo/rastrillo/sessions"
)

// A client that leaves takes its look with it, which no operator can fix. A
// look that ran out of the app's own time tells of a slow database.
func TestALookThatFailsIsLoggedUnlessTheClientLeft(t *testing.T) {
	left, leave := context.WithCancel(t.Context())
	leave()
	late, stop := context.WithDeadline(t.Context(), time.Unix(0, 0))
	defer stop()
	for name, attempt := range map[string]struct {
		ctx    context.Context
		logged bool
	}{
		"the client left":        {left, false},
		"the app's time ran out": {late, true},
	} {
		var logs bytes.Buffer
		store, _ := newTestSessions(t, func(config *sessions.Config) {
			config.Logger = slog.New(slog.NewTextHandler(&logs, nil))
		})
		request := latebody.PostUntil(latebody.SignIn(t, store, "ana"),
			latebody.Form, "title=hello", func() {})
		store.Middleware(http.HandlerFunc(func(
			_ http.ResponseWriter, request *http.Request,
		) {
			if err := request.ParseForm(); err == nil {
				t.Errorf("%s: the look did not fail", name)
			}
		})).ServeHTTP(httptest.NewRecorder(),
			request.WithContext(attempt.ctx))
		if logged := logs.Len() > 0; logged != attempt.logged {
			t.Errorf("%s: logged %t, want %t", name, logged, attempt.logged)
		}
	}
}
