package vault_test

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"amadan.net/rastrillo/rastrillo/crypto"
	"amadan.net/rastrillo/rastrillo/db"
	"amadan.net/rastrillo/rastrillo/migrate"
	"amadan.net/rastrillo/rastrillo/passkey"
	"amadan.net/rastrillo/rastrillo/sessions"
	"amadan.net/rastrillo/rastrillo/vault"
)

func testSessions(t *testing.T) (*sessions.Sessions, *sql.DB) {
	t.Helper()
	d, err := db.Open(filepath.Join(t.TempDir(), "s.db"), nil)
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	t.Cleanup(func() { d.Close() })
	if _, err := migrate.Apply(context.Background(), d, sessions.Schema); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	s, err := sessions.New(sessions.Config{DB: d.Writer(), Origin: "http://app.test"})
	if err != nil {
		t.Fatalf("sessions.New: %v", err)
	}
	return s, d.Writer()
}

// TestRestoreWrapRoundTrip: the pure half of the restore handoff —
// the home seals the credential to the caller's ephemeral key with
// the nonce inside; opening verifies both.
func TestRestoreWrapRoundTrip(t *testing.T) {
	req, kp, err := vault.NewRestoreRequest("http://app.test/vault/restore")
	if err != nil {
		t.Fatalf("NewRestoreRequest: %v", err)
	}
	if req.Nonce == "" || len(req.EphPub) == 0 || req.Ret != "http://app.test/vault/restore" {
		t.Fatalf("request = %+v", req)
	}

	sealed := sealRestoreReturn(t, req, "the-token")

	token, err := vault.OpenRestoreReturn(kp, req.Nonce, sealed)
	if err != nil {
		t.Fatalf("OpenRestoreReturn: %v", err)
	}
	if token != "the-token" {
		t.Fatalf("token = %q", token)
	}

	// A replay under a different nonce fails closed.
	if _, err := vault.OpenRestoreReturn(kp, "other-nonce", sealed); err == nil {
		t.Fatal("OpenRestoreReturn accepted a wrong nonce")
	}
	// Tampered bytes fail closed.
	sealed[len(sealed)-1] ^= 1
	if _, err := vault.OpenRestoreReturn(kp, req.Nonce, sealed); err == nil {
		t.Fatal("OpenRestoreReturn accepted tampered bytes")
	}
}

// sealRestoreReturn plays the home's half: seal {token, nonce} to the
// request's ephemeral public key under the pinned context.
func sealRestoreReturn(t *testing.T, req vault.RestoreRequest, token string) []byte {
	t.Helper()
	sealed, err := crypto.Seal(req.EphPub, "rastrillo/vault/restore/v1",
		[]byte(`{"token":"`+token+`","nonce":"`+req.Nonce+`"}`))
	if err != nil {
		t.Fatalf("seal: %v", err)
	}
	return sealed
}

// TestEnrolHandlerMintsVaultRow: a signed-in POST answers the home
// enrol URL whose fragment payload carries a fresh Method:"vault"
// token — a different row from the browser's own session.
func TestEnrolHandlerMintsVaultRow(t *testing.T) {
	s, _ := testSessions(t)
	h := vault.Handoff{Sessions: s, Home: "https://home.test", Origin: "http://app.test"}

	// A signed-in request: SignIn, carry the cookie, stash via Middleware.
	w0 := httptest.NewRecorder()
	if err := s.SignIn(w0, httptest.NewRequest("POST", "/", nil),
		sessions.Session{Subject: "7", Method: "password",
			AuthTime: time.Now()}); err != nil {
		t.Fatalf("SignIn: %v", err)
	}
	cookie := w0.Result().Cookies()[0]

	r := httptest.NewRequest("POST", "/vault/enrol", nil)
	r.AddCookie(cookie)
	w := httptest.NewRecorder()
	var handler http.Handler = http.HandlerFunc(h.Enrol)
	handler = s.Require(handler)
	handler.ServeHTTP(w, r)

	if w.Code != http.StatusOK {
		t.Fatalf("enrol answered %d: %s", w.Code, w.Body)
	}
	var payload vault.EnrolAnswer
	if err := json.Unmarshal(w.Body.Bytes(), &payload); err != nil {
		t.Fatalf("enrol answer: %v", err)
	}
	if payload.Entry.Token == "" || payload.Entry.Token == cookie.Value {
		t.Fatal("enrol payload must carry a fresh token, not the browser's cookie")
	}
	if !strings.HasPrefix(payload.EnrolURL, "https://home.test/enrol#") {
		t.Fatalf("EnrolURL = %q", payload.EnrolURL)
	}
	if payload.Entry.URL != "http://app.test" || payload.Nonce == "" {
		t.Fatalf("payload = %+v, want the app origin and a nonce", payload)
	}

	// The minted token resolves to a copy of the enrolling session.
	rr := httptest.NewRequest("GET", "/", nil)
	rr.AddCookie(&http.Cookie{Name: s.CookieName(), Value: payload.Entry.Token})
	sess, ok := s.From(rr)
	if !ok || sess.Method != "password" || sess.Subject != "7" {
		t.Fatalf("vault row = %+v ok=%v, want Subject 7 Method password",
			sess, ok)
	}
}

// TestRestoreHandlerAdoptsAndFallsBack: a live token adopts (cookie
// set, redirect to return_to); a dead one redirects to signin with no
// cookie — restore failure is a signin prompt, never an error page.
func TestRestoreHandlerAdoptsAndFallsBack(t *testing.T) {
	s, _ := testSessions(t)
	h := vault.Handoff{Sessions: s, Home: "https://home.test", Origin: "http://app.test"}

	token, err := s.Mint(sessions.Session{Subject: "7", Method: "vault"})
	if err != nil {
		t.Fatalf("Mint: %v", err)
	}

	form := url.Values{"token": {token}, "return_to": {"/notes"}}
	r := httptest.NewRequest("POST", "/vault/restore", strings.NewReader(form.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	w := httptest.NewRecorder()
	h.Restore(w, r)

	if w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/notes" {
		t.Fatalf("restore answered %d → %q, want 303 → /notes", w.Code, w.Header().Get("Location"))
	}
	if len(w.Result().Cookies()) == 0 {
		t.Fatal("restore set no cookie")
	}

	// Dead token: no cookie, off to signin.
	form = url.Values{"token": {"garbage"}}
	r = httptest.NewRequest("POST", "/vault/restore", strings.NewReader(form.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	w = httptest.NewRecorder()
	h.Restore(w, r)
	if w.Code != http.StatusSeeOther || !strings.HasPrefix(w.Header().Get("Location"), "/signin") {
		t.Fatalf("dead-token restore answered %d → %q, want 303 → /signin...", w.Code, w.Header().Get("Location"))
	}
	if len(w.Result().Cookies()) != 0 {
		t.Fatal("dead-token restore set a cookie")
	}
}

// Enrol hands out a new credential for the account, so a session
// proved too long ago, a stolen one say, must not get one.
func TestEnrolRefusesAStaleSession(t *testing.T) {
	store, _ := testSessions(t)
	handoff := vault.Handoff{Sessions: store, Home: "https://home.test",
		Origin: "http://app.test"}
	stale := signedInCookie(t, store, time.Now().Add(-29*24*time.Hour))

	request := httptest.NewRequest("POST", "/vault/enrol", nil)
	request.AddCookie(stale)
	response := httptest.NewRecorder()
	store.Require(http.HandlerFunc(handoff.Enrol)).ServeHTTP(response, request)
	if response.Code == http.StatusOK {
		t.Fatalf("Enrol answered 200 to a session proved 29 days ago: %s",
			response.Body)
	}
}

// A passkey that verified nobody proved possession only, so its session
// mints no second way in, however recent.
func TestEnrolRefusesAPresenceOnlyPasskey(t *testing.T) {
	store, _ := testSessions(t)
	handoff := vault.Handoff{Sessions: store, Home: "https://home.test",
		Origin: "http://app.test"}
	cookie := cookieFor(t, store, sessions.Session{Subject: "7",
		Method: passkey.MethodUnverified, AuthTime: time.Now()})

	request := httptest.NewRequest("POST", "/vault/enrol", nil)
	request.AddCookie(cookie)
	response := httptest.NewRecorder()
	store.Require(http.HandlerFunc(handoff.Enrol)).ServeHTTP(response, request)
	if response.Code == http.StatusOK {
		t.Fatalf("Enrol answered 200 to a presence-only passkey: %s",
			response.Body)
	}
}

// The token Enrol mints copies the session, so it is worth no more than
// the session: the same method and proof time, so any policy reading
// them, signin's for adding a way in say, decides both alike.
func TestEnrolledTokenIsWorthNoMoreThanItsSession(t *testing.T) {
	store, _ := testSessions(t)
	proved := time.Now().Add(-5 * time.Minute).Truncate(time.Second)
	cookie := cookieFor(t, store, sessions.Session{Subject: "7",
		Method: passkey.Method, AuthTime: proved})
	parent, _ := store.From(withCookie(cookie))
	copied, ok := store.From(withCookie(enrol(t, store, cookie)))
	if !ok || copied.Method != parent.Method ||
		!copied.AuthTime.Equal(parent.AuthTime) {
		t.Fatalf("the minted token is %q proved at %v, want the "+
			"session's own %q at %v", copied.Method, copied.AuthTime,
			parent.Method, parent.AuthTime)
	}
}

// The minted token is a copy of the session, so it ends when the
// session does: signing the session out ends it too.
func TestEnrolledTokenEndsWhenItsSessionSignsOut(t *testing.T) {
	store, _ := testSessions(t)
	cookie := signedInCookie(t, store, time.Now())
	minted := enrol(t, store, cookie)
	store.SignOut(httptest.NewRecorder(), withCookie(cookie))
	if _, ok := store.From(withCookie(minted)); ok {
		t.Fatal("the minted token outlived its session's sign-out")
	}
}

// Nor can the copy outlive the session's own expiry: a session an hour
// from its end mints a token that ends with it, not one with a new TTL.
func TestEnrolledTokenExpiresWithItsSession(t *testing.T) {
	store, database := testSessions(t)
	cookie := signedInCookie(t, store, time.Now())
	ends := time.Now().Add(time.Hour).UTC().Format(time.RFC3339)
	if _, err := database.Exec(`UPDATE sessions SET expires_at = ?`,
		ends); err != nil {
		t.Fatal(err)
	}
	minted := enrol(t, store, cookie)
	var expires string
	err := database.QueryRow(`SELECT expires_at FROM sessions
		WHERE token_hash = ?`, sessions.HashToken(minted.Value)).
		Scan(&expires)
	if err != nil || expires > ends {
		t.Fatalf("the minted token expires at %q (%v), after its "+
			"session's %q", expires, err, ends)
	}
}

// Restore is posted before anyone is known, so it must stop reading a
// body far larger than a token: a multipart one would spill to disk.
func TestRestoreReadsASmallBodyAtMost(t *testing.T) {
	t.Setenv("TMPDIR", t.TempDir())
	store, _ := testSessions(t)
	handoff := vault.Handoff{Sessions: store, Home: "https://home.test",
		Origin: "http://app.test"}
	var form bytes.Buffer
	writer := multipart.NewWriter(&form)
	_ = writer.WriteField("token", "x")
	part, _ := writer.CreateFormFile("junk", "junk.bin")
	_, _ = part.Write(bytes.Repeat([]byte{'z'}, 2<<20))
	_ = writer.Close()
	body := &countingBody{reader: &form}
	request := httptest.NewRequest("POST", "/vault/restore", body)
	request.Header.Set("Content-Type", writer.FormDataContentType())
	handoff.Restore(httptest.NewRecorder(), request)
	if request.MultipartForm != nil {
		_ = request.MultipartForm.RemoveAll()
	}
	if body.read > 1<<20 {
		t.Fatalf("Restore read %d bytes of a stranger's post, want at "+
			"most 1 MiB", body.read)
	}
}

// countingBody is a request body that counts what the handler read.
type countingBody struct {
	reader io.Reader
	read   int64
}

func (body *countingBody) Read(into []byte) (int, error) {
	count, err := body.reader.Read(into)
	body.read += int64(count)
	return count, err
}

// enrol runs Enrol behind RequireFresh for cookie's session and returns
// the minted token as a session cookie.
func enrol(
	t *testing.T, store *sessions.Sessions, cookie *http.Cookie,
) *http.Cookie {
	t.Helper()
	handoff := vault.Handoff{Sessions: store, Home: "https://home.test",
		Origin: "http://app.test"}
	request := httptest.NewRequest("POST", "/vault/enrol", nil)
	request.AddCookie(cookie)
	response := httptest.NewRecorder()
	store.RequireFresh(10*time.Minute)(http.HandlerFunc(handoff.Enrol)).
		ServeHTTP(response, request)
	var answer vault.EnrolAnswer
	if err := json.Unmarshal(response.Body.Bytes(), &answer); err != nil {
		t.Fatalf("Enrol answered %d: %s", response.Code, response.Body)
	}
	return &http.Cookie{Name: store.CookieName(), Value: answer.Entry.Token}
}

func withCookie(cookie *http.Cookie) *http.Request {
	request := httptest.NewRequest("GET", "/", nil)
	request.AddCookie(cookie)
	return request
}

// signedInCookie signs subject 7 in by link, proved at proved, and
// returns the session cookie.
func signedInCookie(
	t *testing.T, store *sessions.Sessions, proved time.Time,
) *http.Cookie {
	t.Helper()
	return cookieFor(t, store, sessions.Session{Subject: "7",
		Method: "magiclink", AuthTime: proved})
}

// cookieFor signs session in and returns its cookie.
func cookieFor(
	t *testing.T, store *sessions.Sessions, session sessions.Session,
) *http.Cookie {
	t.Helper()
	response := httptest.NewRecorder()
	err := store.SignIn(response, httptest.NewRequest("POST", "/", nil),
		session)
	if err != nil {
		t.Fatal(err)
	}
	return response.Result().Cookies()[0]
}
