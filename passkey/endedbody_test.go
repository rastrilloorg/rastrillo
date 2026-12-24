package passkey_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"amadan.net/rastrillo/rastrillo/internal/latebody"
	"amadan.net/rastrillo/rastrillo/webauthn/authtest"
)

// postLate is postJSON for a person who is signed out everywhere just
// before the end of the body.
func postLate(
	t *testing.T, env env, handler http.HandlerFunc, cookie *http.Cookie,
	body any,
) int {
	t.Helper()
	text, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	response := httptest.NewRecorder()
	handler(response, latebody.Post(t, env.sess, cookie, "application/json",
		string(text)))
	return response.Code
}

// A passkey outlives the session that added it, so a session that has
// ended must not leave one behind.
func TestAnEndedSessionRegistersNoPasskey(t *testing.T) {
	env := newEnv(t)
	cookie := env.signIn(t, "alice")
	key, err := authtest.New()
	if err != nil {
		t.Fatal(err)
	}
	challenge := challengeFrom(t,
		postJSON(t, env.h.RegisterBegin, cookie, nil))
	clientData, attestation := key.Create(challenge,
		authtest.Options{RPID: testRPID, Origin: testOrigin})
	status := postLate(t, env, env.h.RegisterFinish, cookie,
		map[string]string{
			"clientDataJSON":    b64(clientData),
			"attestationObject": b64(attestation),
		})
	list, err := env.h.List("alice")
	if err != nil {
		t.Fatal(err)
	}
	if status != http.StatusForbidden || len(list) > 0 {
		t.Errorf("answered %d and alice holds %d passkeys, want 403 and none",
			status, len(list))
	}
}

// A step-up gives the person a new session, so one that has ended must not
// be revived by it.
func TestAnEndedSessionIsNotSteppedUp(t *testing.T) {
	env := newEnv(t)
	key, err := authtest.New()
	if err != nil {
		t.Fatal(err)
	}
	cookie := enroll(t, env, env.signIn(t, "alice"), key)
	challenge := challengeFrom(t,
		postJSON(t, env.h.StepUpBegin, cookie, nil))
	clientData, authData, signature, err := key.Get(challenge,
		authtest.Options{RPID: testRPID, Origin: testOrigin})
	if err != nil {
		t.Fatal(err)
	}
	status := postLate(t, env, env.h.StepUpFinish, cookie,
		map[string]string{
			"id":                b64(key.CredID),
			"clientDataJSON":    b64(clientData),
			"authenticatorData": b64(authData),
			"signature":         b64(signature),
		})
	if status != http.StatusForbidden {
		t.Errorf("answered %d, want 403", status)
	}
}

// When nobody could look, the person has not signed out, and the ceremony
// did not fail either.
func TestAPasskeyIsNotRefusedAsSignedOutWhenNobodyCouldLook(t *testing.T) {
	env := newEnv(t)
	response := httptest.NewRecorder()
	env.h.StepUpFinish(response, latebody.PostUntil(env.signIn(t, "alice"),
		"application/json", `{"id":"a"}`, func() { env.db.Close() }))
	if response.Code != http.StatusInternalServerError ||
		strings.Contains(response.Body.String(), "signed out") {
		t.Errorf("answered %d %s, want 500 and no word of signing out",
			response.Code, response.Body)
	}
}
