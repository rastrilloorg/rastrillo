package signin

import (
	"net/http"
	"net/url"
	"testing"

	"amadan.net/rastrillo/rastrillo/sessions"
)

// A person changes their passphrase because someone else may know it. That
// person's session must not outlive the passphrase, and the one that made
// the change must. A first passphrase was never known to anyone, so it
// signs nobody out.
func TestReplacingAPassphraseSignsOutEverywhereElse(t *testing.T) {
	test, _ := viewRig(t, nil)
	here, elsewhere := test.linkSession(), test.linkSession()
	other := test.signedIn(sessions.Session{Subject: "bea@example.com",
		Method: "magiclink", AuthTime: test.clock.now})
	signedIn := func(cookie *http.Cookie) bool {
		_, ok := test.signins.config.Sessions.From(requestWith(cookie))
		return ok
	}
	set := func(passphrase string) {
		t.Helper()
		answer := test.postTo(test.signins.AddPassphrase, AddPassphrasePath,
			url.Values{"passphrase": {passphrase}}, here)
		if answer.Code != http.StatusOK {
			t.Fatalf("setting a passphrase answered %d", answer.Code)
		}
	}
	set("the first of her passphrases")
	if !signedIn(elsewhere) || !signedIn(here) {
		t.Fatal("a first passphrase signed someone out")
	}
	set("the second of her passphrases")
	if signedIn(elsewhere) {
		t.Error("her other session outlived the passphrase it knew")
	}
	if !signedIn(here) || !signedIn(other) {
		t.Error("signed out here, or signed someone else out")
	}
}
