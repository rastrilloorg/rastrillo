package sessions_test

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"amadan.net/rastrillo/rastrillo/internal/servertest"
	"amadan.net/rastrillo/rastrillo/sessions"
)

// TestMintReturnsTokenWithoutCookie: Mint creates a live row and hands
// back its token; no ResponseWriter is involved, so nothing can set a
// cookie — the credential is for somewhere other than this browser.
func TestMintReturnsTokenWithoutCookie(t *testing.T) {
	s, _ := newTestSessions(t, nil)

	token, err := s.Mint(sessions.Session{Subject: "7", Method: "vault"})
	if err != nil {
		t.Fatalf("Mint: %v", err)
	}
	if token == "" {
		t.Fatal("Mint returned an empty token")
	}

	// The row is real: presenting the token as a cookie resolves it.
	r := httptest.NewRequest("GET", "/", nil)
	r.AddCookie(&http.Cookie{Name: s.CookieName(), Value: token})
	sess, ok := s.From(r)
	if !ok {
		t.Fatal("minted token did not resolve to a session")
	}
	if sess.Subject != "7" || sess.Method != "vault" {
		t.Fatalf("minted session = %+v, want Subject 7 Method vault", sess)
	}
}

// TestAdoptSetsCookieForLiveToken: Adopt verifies the presented token
// and binds this browser to the existing row — no new row is minted.
func TestAdoptSetsCookieForLiveToken(t *testing.T) {
	s, _ := newTestSessions(t, nil)

	token, err := s.Mint(sessions.Session{Subject: "7", Method: "vault"})
	if err != nil {
		t.Fatalf("Mint: %v", err)
	}

	w := httptest.NewRecorder()
	r := httptest.NewRequest("POST", "/vault/restore", nil)
	sess, ok := s.Adopt(w, r, token)
	if !ok {
		t.Fatal("Adopt refused a live token")
	}
	if sess.Subject != "7" {
		t.Fatalf("Adopt session = %+v, want Subject 7", sess)
	}
	c := cookieFrom(t, w, s.CookieName())
	if c.Value != token {
		t.Fatal("Adopt set a cookie that is not the presented token — it should adopt, not mint")
	}
}

// TestAdoptRefusesDeadTokens: a garbage token and an expired row both
// refuse without setting any cookie.
func TestAdoptRefusesDeadTokens(t *testing.T) {
	s, _ := newTestSessions(t, func(c *sessions.Config) { c.TTL = time.Millisecond })

	token, err := s.Mint(sessions.Session{Subject: "7", Method: "vault"})
	if err != nil {
		t.Fatalf("Mint: %v", err)
	}
	time.Sleep(5 * time.Millisecond) // outlive the 1ms TTL

	for name, tok := range map[string]string{"expired": token, "garbage": "not-a-token"} {
		w := httptest.NewRecorder()
		r := httptest.NewRequest("POST", "/vault/restore", nil)
		if _, ok := s.Adopt(w, r, tok); ok {
			t.Fatalf("%s: Adopt accepted a dead token", name)
		}
		if len(w.Result().Cookies()) != 0 {
			t.Fatalf("%s: Adopt set a cookie on refusal", name)
		}
	}
}

// A copy MintFor makes ends with the session it copies, however that
// session ends: here through the inventory's Revoke, and a copy made
// with no session to copy is refused.
func TestMintForEndsWhenItsParentIsRevoked(t *testing.T) {
	store, _ := newTestSessions(t, nil)
	response := httptest.NewRecorder()
	err := store.SignIn(response, httptest.NewRequest("POST", "/", nil),
		sessions.Session{Subject: "7", AuthTime: time.Now()})
	if err != nil {
		t.Fatal(err)
	}
	parent := response.Result().Cookies()[0]
	request := httptest.NewRequest("POST", "/", nil)
	request.AddCookie(parent)
	token, err := store.MintFor(request,
		sessions.Session{Subject: "7", AuthTime: time.Now()})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Revoke("7", sessions.HashToken(parent.Value)); err != nil {
		t.Fatal(err)
	}
	copied := httptest.NewRequest("GET", "/", nil)
	copied.AddCookie(&http.Cookie{Name: store.CookieName(), Value: token})
	if _, ok := store.From(copied); ok {
		t.Fatal("the copy outlived its parent's revocation")
	}
	_, err = store.MintFor(httptest.NewRequest("POST", "/", nil),
		sessions.Session{Subject: "7"})
	if !errors.Is(err, sessions.ErrNoParent) {
		t.Fatalf("MintFor with no session = %v, want ErrNoParent", err)
	}
}

// A copy of a copy, a session restored from the vault and enrolled
// again say, ends with the original too, however the original ends.
func TestMintForCopiesOfCopiesEndWithTheOriginal(t *testing.T) {
	for name, end := range map[string]func(*sessions.Sessions, *http.Cookie){
		"sign out": func(store *sessions.Sessions, original *http.Cookie) {
			request := httptest.NewRequest("POST", "/", nil)
			request.AddCookie(original)
			store.SignOut(httptest.NewRecorder(), request)
		},
		"revoke": func(store *sessions.Sessions, original *http.Cookie) {
			_ = store.Revoke("7", sessions.HashToken(original.Value))
		},
	} {
		store, _ := newTestSessions(t, nil)
		original := signedIn(t, store)
		grandchild := mintFrom(t, store, mintFrom(t, store, original))
		end(store, original)
		if _, ok := store.From(withSession(grandchild)); ok {
			t.Errorf("%s: a copy of a copy outlived the original", name)
		}
	}
}

// Changing a password from a copy ends the session it was made from. Whoever
// still has that one's cookie, or another from between them, must not be able
// to sign out the copy with it. Ending the copy still ends its own.
func TestASessionThatIsKeptIsNobodysCopy(t *testing.T) {
	store, _ := newTestSessions(t, nil)
	original := signedIn(t, store)
	between := mintFrom(t, store, original)
	kept := mintFrom(t, store, between)
	ended, err := store.RevokeOthers(withSession(kept), "7")
	if err != nil || ended != 2 {
		t.Fatalf("RevokeOthers = %d, %v, want 2", ended, err)
	}
	for name, old := range map[string]*http.Cookie{
		"the original": original, "the one between": between,
	} {
		if err := store.TrySignOut(
			httptest.NewRecorder(), withSession(old)); err != nil {
			t.Fatal(err)
		}
		if !alive(store, kept) {
			t.Fatalf("%s, which had ended, signed out the one kept", name)
		}
	}
	later := mintFrom(t, store, kept)
	if err := store.TrySignOut(
		httptest.NewRecorder(), withSession(kept)); err != nil {
		t.Fatal(err)
	}
	if alive(store, later) {
		t.Fatal("a copy outlived the session it was made from")
	}
}

// If the others cannot be ended, the one that asked is still a copy, and
// ends with the session it was made from.
func TestASessionStaysACopyWhenTheOthersDoNotEnd(t *testing.T) {
	store, database := newTestSessions(t, nil)
	original := signedIn(t, store)
	kept := mintFrom(t, store, original)
	allow := servertest.RefuseDelete(t, database,
		servertest.SQL(t, database, "{sessions}"), "subject = '7'")
	if _, err := store.RevokeOthers(withSession(kept), "7"); err == nil {
		t.Fatal("RevokeOthers ended sessions that cannot be deleted")
	}
	allow()
	if err := store.TrySignOut(
		httptest.NewRecorder(), withSession(original)); err != nil {
		t.Fatal(err)
	}
	if alive(store, kept) {
		t.Fatal("the copy outlived the session it was made from")
	}
}

// An empty handle names no session: Revoke refuses it, as it always
// did, and ends none of the sessions that copy nothing.
func TestRevokeWithAnEmptyHandleEndsNothing(t *testing.T) {
	store, _ := newTestSessions(t, nil)
	session := signedIn(t, store)
	if err := store.Revoke("7", ""); !errors.Is(err, sessions.ErrNotYours) {
		t.Fatalf("Revoke(\"7\", \"\") = %v, want ErrNotYours", err)
	}
	if _, ok := store.From(withSession(session)); !ok {
		t.Fatal("Revoke with an empty handle ended a session")
	}
}

// A revoked or expired session has nothing left to copy.
func TestMintForRefusesASessionThatHasEnded(t *testing.T) {
	store, _ := newTestSessions(t, nil)
	original := signedIn(t, store)
	_ = store.Revoke("7", sessions.HashToken(original.Value))
	_, err := store.MintFor(withSession(original),
		sessions.Session{Subject: "7", AuthTime: time.Now()})
	if !errors.Is(err, sessions.ErrNoParent) {
		t.Fatalf("MintFor from a revoked session = %v, want ErrNoParent",
			err)
	}
}

// signedIn signs subject 7 in now and returns the session cookie.
func signedIn(t *testing.T, store *sessions.Sessions) *http.Cookie {
	t.Helper()
	response := httptest.NewRecorder()
	err := store.SignIn(response, httptest.NewRequest("POST", "/", nil),
		sessions.Session{Subject: "7", AuthTime: time.Now()})
	if err != nil {
		t.Fatal(err)
	}
	return response.Result().Cookies()[0]
}

// mintFrom copies parent's session and returns the copy as a cookie.
func mintFrom(
	t *testing.T, store *sessions.Sessions, parent *http.Cookie,
) *http.Cookie {
	t.Helper()
	token, err := store.MintFor(withSession(parent),
		sessions.Session{Subject: "7", AuthTime: time.Now()})
	if err != nil {
		t.Fatal(err)
	}
	return &http.Cookie{Name: store.CookieName(), Value: token}
}

func withSession(cookie *http.Cookie) *http.Request {
	request := httptest.NewRequest("POST", "/", nil)
	request.AddCookie(cookie)
	return request
}
