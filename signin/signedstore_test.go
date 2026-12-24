package signin

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"amadan.net/rastrillo/rastrillo/sessions"
)

func signedStore(t *testing.T) *sessions.Sessions {
	t.Helper()
	key, err := sessions.NewSigningKey("k1")
	if err != nil {
		t.Fatal(err)
	}
	epoch := func(context.Context, string) (int64, error) { return 1, nil }
	store, err := sessions.New(sessions.Config{Origin: testOrigin,
		Signed: &sessions.Signed{Name: "ppl", Key: key, Epoch: epoch}})
	if err != nil {
		t.Fatalf("sessions.New with signed cookies: %v", err)
	}
	return store
}

// Signed cookies keep no rows, so there is no other session to end. The
// new passphrase is stored by then, and an error would tell the person it
// was not.
func TestAPassphraseIsReplacedWhenSessionsAreSignedCookies(t *testing.T) {
	test, _ := viewRig(t, func(config *Config) {
		config.Sessions = signedStore(t)
	})
	const subject = "account-1"
	response := httptest.NewRecorder()
	err := test.signins.config.Sessions.SignIn(response,
		httptest.NewRequest(http.MethodPost, testOrigin+"/", nil),
		sessions.Session{Subject: subject, Method: "magiclink",
			AuthTime: test.clock.now})
	if err != nil {
		t.Fatalf("SignIn: %v", err)
	}
	cookie := response.Result().Cookies()[0]
	for _, passphrase := range []string{
		"the first of her passphrases", "the second of her passphrases",
	} {
		answer := test.postTo(test.signins.AddPassphrase, AddPassphrasePath,
			url.Values{"passphrase": {passphrase}}, cookie)
		if answer.Code != http.StatusOK {
			t.Errorf("setting %q answered %d %q, want 200",
				passphrase, answer.Code, answer.Body)
		}
	}
	matched, err := test.signins.verifyPassphrase(t.Context(), "", subject,
		"the second of her passphrases")
	if err != nil || !matched {
		t.Errorf("the second passphrase: %v, %v, want it kept", matched, err)
	}
}
