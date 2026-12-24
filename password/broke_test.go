package password_test

import (
	"bytes"
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"amadan.net/rastrillo/rastrillo/password"
)

// A client that left is no failure of the app. A lookup that outlasts the
// app's own time limit is one, and so is a lookup that cancelled itself,
// which the operator must hear about.
func TestOnlyAClientThatLeftGoesUnlogged(t *testing.T) {
	left, leave := context.WithCancel(t.Context())
	leave()
	late, stop := context.WithDeadline(t.Context(), time.Unix(0, 0))
	defer stop()
	for name, attempt := range map[string]struct {
		ctx    context.Context
		err    error
		status int
		logged bool
	}{
		"the client left": {left, context.Canceled,
			http.StatusServiceUnavailable, false},
		"the app's time ran out": {late, context.DeadlineExceeded,
			http.StatusInternalServerError, true},
		"the lookup cancelled itself": {t.Context(), context.Canceled,
			http.StatusInternalServerError, true},
	} {
		t.Run(name, func(t *testing.T) {
			var logs bytes.Buffer
			env := newTestEnv(t, func(config *password.Config) {
				config.Logger = slog.New(slog.NewTextHandler(&logs, nil))
				config.Lookup = func(context.Context, string) (
					int64, string, error,
				) {
					return 0, "", attempt.err
				}
			})
			answer := httptest.NewRecorder()
			env.h.Signin(answer, signinRequest("ada@example.com",
				"whatever0", "").WithContext(attempt.ctx))
			logged := logs.Len() > 0
			if answer.Code != attempt.status || logged != attempt.logged {
				t.Errorf("answered %d, logged %t, want %d and %t",
					answer.Code, logged, attempt.status, attempt.logged)
			}
		})
	}
}
