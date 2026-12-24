package password_test

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"amadan.net/rastrillo/rastrillo/internal/latebody"
	"amadan.net/rastrillo/rastrillo/password"
)

// Signing in needs no session, so an old one that ends while the form
// arrives must not get in the way.
func TestSigninGoesOnWhenAnOldSessionEnds(t *testing.T) {
	env := newTestEnv(t, nil)
	hash, err := password.Hash("s3cretpw")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := env.store.create(t.Context(), "ana@example.com",
		hash); err != nil {
		t.Fatal(err)
	}
	request := latebody.Post(t, env.sess, latebody.SignIn(t, env.sess, "1"),
		latebody.Form, "email=ana@example.com&password=s3cretpw")
	response := httptest.NewRecorder()
	env.sess.Middleware(http.HandlerFunc(env.h.Signin)).
		ServeHTTP(response, request)
	if response.Code != http.StatusSeeOther {
		t.Errorf("answered %d %q, want 303", response.Code, response.Body)
	}
}
