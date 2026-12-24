package signin

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"amadan.net/rastrillo/rastrillo/internal/latebody"
	"amadan.net/rastrillo/rastrillo/webauthn/authtest"
)

// newPasskey is the JSON that finishes adding a passkey for cookie's
// person, with padding characters in a field nobody reads.
func (test *rig) newPasskey(cookie *http.Cookie, padding int) string {
	test.t.Helper()
	device, err := authtest.New()
	if err != nil {
		test.t.Fatal(err)
	}
	challenge := challengeOf(test.t, postJSONTo(test.t,
		test.signins.RegisterBegin, RegisterBeginPath, cookie, struct{}{}))
	clientData, attestation := device.Create(challenge,
		authtest.Options{RPID: "app.test", Origin: testOrigin})
	body, err := json.Marshal(map[string]string{
		"clientDataJSON":    encoded(clientData),
		"attestationObject": encoded(attestation),
		"padding":           strings.Repeat("a", padding)})
	if err != nil {
		test.t.Fatal(err)
	}
	return string(body)
}

// The forms here take 64 KiB. A passkey's JSON is no form, and the passkey
// package takes 1 MiB of it.
func TestAPasskeyMayBeLargerThanAForm(t *testing.T) {
	test, _ := viewRig(t, nil)
	cookie := test.linkSession()
	response := postJSONTo(t, test.signins.RegisterFinish,
		RegisterFinishPath, cookie,
		json.RawMessage(test.newPasskey(cookie, 2*maxFormBytes)))
	if response.Code != http.StatusOK {
		t.Errorf("answered %d %s, want 200", response.Code, response.Body)
	}
}

// The passkey package looks at the session again after the JSON, so the
// page in front of it must leave that look to it.
func TestAnEndedSessionAddsNoPasskeyThroughMiddleware(t *testing.T) {
	test, _ := viewRig(t, nil)
	store, cookie := test.signins.config.Sessions, test.linkSession()
	response := httptest.NewRecorder()
	store.Middleware(http.HandlerFunc(test.signins.RegisterFinish)).
		ServeHTTP(response, latebody.Post(t, store, cookie,
			"application/json", test.newPasskey(cookie, 0)))
	added, err := test.signins.passkeys.List(ana)
	if err != nil {
		t.Fatal(err)
	}
	if response.Code != http.StatusForbidden || len(added) != 0 {
		t.Errorf("answered %d and %d passkeys were added, want 403 and none",
			response.Code, len(added))
	}
}
