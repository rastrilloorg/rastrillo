package totp_test

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"amadan.net/rastrillo/rastrillo/internal/latebody"
	"amadan.net/rastrillo/rastrillo/totp"
)

// A step-up gives the person a new session, so one that has ended must not
// be revived by it.
func TestStepUpRefusesASessionThatEndedMeanwhile(t *testing.T) {
	env := newEnv(t)
	key := enrol(t, env, "42")
	code, err := totp.Code(key, time.Now().Add(period))
	if err != nil {
		t.Fatal(err)
	}
	request := latebody.Post(t, env.sess,
		signIn(t, env, "42", time.Now().Add(-time.Hour)), latebody.Form,
		"code="+code)
	response := httptest.NewRecorder()
	env.h.StepUp(response, request)
	if _, revived := sessionFrom(t, env, response); revived ||
		response.Code != http.StatusForbidden {
		t.Errorf("answered %d, signed in again: %v; want 403 and false",
			response.Code, revived)
	}
}

// When nobody could look, the person has not signed out.
func TestStepUpDoesNotSaySignedOutWhenNobodyCouldLook(t *testing.T) {
	env := newEnv(t)
	enrol(t, env, "42")
	response := httptest.NewRecorder()
	env.h.StepUp(response, latebody.PostUntil(
		signIn(t, env, "42", time.Now().Add(-time.Hour)), latebody.Form,
		"code=000000", func() { env.db.Close() }))
	if response.Code != http.StatusInternalServerError {
		t.Errorf("answered %d %q, want 500", response.Code, response.Body)
	}
}
