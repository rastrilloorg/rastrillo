package apitoken_test

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"amadan.net/rastrillo/rastrillo/internal/latebody"
)

// A token outlives the session that made it, so a session that has ended
// must not leave one behind.
func TestNoTokenIsMintedForAnEndedSession(t *testing.T) {
	tokens, handlers, _ := newPage(t, nil)
	store := latebody.Store(t)
	request := latebody.Post(t, store, latebody.SignIn(t, store, "42"),
		latebody.Form, "for_self=on&access=write&expiry=90")
	response := httptest.NewRecorder()
	store.Require(http.HandlerFunc(handlers.Create)).
		ServeHTTP(response, request)
	minted, err := tokens.List(t.Context(), "42")
	if err != nil {
		t.Fatal(err)
	}
	if response.Code != http.StatusForbidden || len(minted) != 0 {
		t.Errorf("answered %d with %d tokens minted, want 403 and none",
			response.Code, len(minted))
	}
}
