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

// A lookup that outlasts the app's own time limit is a slow database, which
// the operator must hear about. A client that left is not.
func TestOnlyAClientThatLeftGoesUnlogged(t *testing.T) {
	left, leave := context.WithCancel(t.Context())
	leave()
	late, stop := context.WithDeadline(t.Context(), time.Unix(0, 0))
	defer stop()
	for name, attempt := range map[string]struct {
		ctx    context.Context
		status int
		logged bool
	}{
		"the client left": {left, http.StatusServiceUnavailable, false},
		"the app's time ran out": {
			late, http.StatusInternalServerError, true},
	} {
		t.Run(name, func(t *testing.T) {
			var logs bytes.Buffer
			env := newTestEnv(t, func(config *password.Config) {
				config.Logger = slog.New(slog.NewTextHandler(&logs, nil))
				config.Lookup = func(ctx context.Context, _ string) (
					int64, string, error,
				) {
					return 0, "", ctx.Err()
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
