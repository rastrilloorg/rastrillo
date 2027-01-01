package passkey_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"amadan.net/rastrillo/rastrillo/passkey"
	"amadan.net/rastrillo/rastrillo/webauthn/authtest"
)

// answer is authenticator's answer to challenge, as the page sends it. It
// counts nothing, as synced passkeys do, so that only the challenge can stop
// a second use.
func answer(
	t *testing.T, authenticator *authtest.Authenticator, challenge []byte,
) map[string]string {
	t.Helper()
	none := uint32(0)
	clientData, authData, signature, err := authenticator.Get(challenge,
		authtest.Options{RPID: testRPID, Origin: testOrigin, Count: &none})
	if err != nil {
		t.Fatal(err)
	}
	return map[string]string{"id": b64(authenticator.CredID),
		"clientDataJSON":    b64(clientData),
		"authenticatorData": b64(authData), "signature": b64(signature)}
}

func discoverChallenge(t *testing.T, test env) []byte {
	t.Helper()
	return challengeFrom(t, postJSON(t, test.h.DiscoverBegin, nil, nil))
}

// finishes posts body to DiscoverFinish and wants it to answer code.
func finishes(t *testing.T, test env, body map[string]string, code int) {
	t.Helper()
	got := postJSON(t, test.h.DiscoverFinish, nil, body)
	if got.Code != code {
		t.Errorf("DiscoverFinish = %d %s, want %d",
			got.Code, got.Body, code)
	}
}

// challengeRows is how many challenges are stored, spent ones too.
func challengeRows(t *testing.T, test env) (rows int) {
	t.Helper()
	err := test.db.QueryRow(
		`SELECT COUNT(*) FROM passkey_challenges`).Scan(&rows)
	if err != nil {
		t.Fatal(err)
	}
	return rows + spentRows(t, test)
}

func spentRows(t *testing.T, test env) (rows int) {
	t.Helper()
	err := test.db.QueryRow(
		`SELECT COUNT(*) FROM passkey_discover_spent`).Scan(&rows)
	if err != nil {
		t.Fatal(err)
	}
	return rows
}

// Anyone can ask for a challenge and send an answer. Until a passkey
// somebody registered has signed one, neither may store anything, or a
// script could fill the table and hold the one connection that writes.
func TestAStrangerStoresNothing(t *testing.T) {
	test := newEnv(t)
	mine, _ := authtest.New()
	enroll(t, test, test.signIn(t, "alice"), mine)
	stranger, _ := authtest.New()
	for range 20 {
		challenge := discoverChallenge(t, test)
		if rows := challengeRows(t, test); rows != 0 {
			t.Fatalf("%d rows were stored for a stranger", rows)
		}
		finishes(t, test, answer(t, stranger, challenge), 400)
		forged := answer(t, stranger, challenge)
		forged["id"] = b64(mine.CredID)
		finishes(t, test, forged, 400)
	}
	if rows := challengeRows(t, test); rows != 0 {
		t.Errorf("%d rows were stored for a wrong answer", rows)
	}
	finishes(t, test, answer(t, mine, discoverChallenge(t, test)), 200)
	if rows := challengeRows(t, test); rows != 1 {
		t.Errorf("%d rows after a sign-in, want the spent one", rows)
	}
}

// Somebody with a copy of a passkey's answer must not use it again. An older
// version of the app that runs beside this one deletes any challenge it is
// asked about, so emptying its table must change nothing.
func TestASpentChallengeStaysSpent(t *testing.T) {
	var why error
	test := newEnvWith(t, func(config *passkey.Config) {
		config.Refused = func(_ *http.Request, err error) { why = err }
	})
	mine, _ := authtest.New()
	enroll(t, test, test.signIn(t, "alice"), mine)
	body := answer(t, mine, discoverChallenge(t, test))
	finishes(t, test, body, 200)
	_, err := test.db.Exec(`DELETE FROM passkey_challenges`)
	if err != nil {
		t.Fatal(err)
	}
	if err := passkey.Sweep(test.db, time.Now()); err != nil {
		t.Fatal(err)
	}
	finishes(t, test, body, 400)
	if !errors.Is(why, passkey.ErrSpent) {
		t.Errorf("refused for %v, want that it is spent", why)
	}
}

func TestOneOfManyAnswersToAChallengeSignsIn(t *testing.T) {
	test := newEnv(t)
	mine, _ := authtest.New()
	enroll(t, test, test.signIn(t, "alice"), mine)
	body := answer(t, mine, discoverChallenge(t, test))
	codes := make(chan int)
	const many = 16
	for range many {
		go func() {
			got := postJSON(t, test.h.DiscoverFinish, nil, body)
			codes <- got.Code
		}()
	}
	signedIn, refused := 0, 0
	for range many {
		switch <-codes {
		case 200:
			signedIn++
		case 400:
			refused++
		}
	}
	if signedIn != 1 || refused != many-1 {
		t.Errorf("of %d answers %d signed in and %d were refused, want 1 and"+
			" the rest", many, signedIn, refused)
	}
}

// Anyone can post an answer and leave, so that is no error to log. What is
// wrong with the database is one, whether they left or not.
func TestSomebodyWhoLeavesIsNotLogged(t *testing.T) {
	for _, broken := range []bool{false, true} {
		var logs bytes.Buffer
		test := newEnvWith(t, func(config *passkey.Config) {
			config.Logger = slog.New(slog.NewTextHandler(&logs, nil))
		})
		mine, _ := authtest.New()
		sent, err := json.Marshal(
			answer(t, mine, discoverChallenge(t, test)))
		if err != nil {
			t.Fatal(err)
		}
		want := http.StatusServiceUnavailable
		if broken {
			want = http.StatusInternalServerError
			test.db.Close()
		}
		gone, leave := context.WithCancel(t.Context())
		leave()
		request := httptest.NewRequestWithContext(gone, "POST",
			testOrigin+"/passkey", bytes.NewReader(sent))
		response := httptest.NewRecorder()
		test.h.DiscoverFinish(response, request)
		if response.Code != want || (logs.Len() > 0) != broken {
			t.Errorf("broken %v: answered %d, want %d, and logged %q",
				broken, response.Code, want, logs.String())
		}
	}
}

// A challenge counts only if this app made it, and for two minutes.
func TestDiscoverRefusesAChallengeItDidNotMake(t *testing.T) {
	test := newEnv(t)
	mine, _ := authtest.New()
	enroll(t, test, test.signIn(t, "alice"), mine)
	good := discoverChallenge(t, test)
	for at := range good {
		changed := append([]byte(nil), good...)
		changed[at] ^= 1
		finishes(t, test, answer(t, mine, changed), 400)
	}
	for _, bad := range [][]byte{
		good[:len(good)-1], append(good[:len(good):len(good)], 0),
		good[:16], make([]byte, len(good)),
		passkey.Sealed(make([]byte, 32), make([]byte, 16),
			time.Now().Add(time.Minute)),
	} {
		finishes(t, test, answer(t, mine, bad), 400)
	}
	finishes(t, test, answer(t, mine, good), 200)
}

// sealedFor is a challenge of the app's own that ends after left.
func sealedFor(t *testing.T, test env, left time.Duration) []byte {
	t.Helper()
	discoverChallenge(t, test) // the first one makes the key
	var key []byte
	err := test.db.QueryRow(
		`SELECT key FROM passkey_discover_key`).Scan(&key)
	if err != nil {
		t.Fatal(err)
	}
	return passkey.Sealed(key, []byte("sixteen bytes   "),
		time.Now().Add(left))
}

// The database's clock decides as the challenge is spent, since a request can
// wait for long after this process looked at its own. And whoever reads the
// key in a backup cannot make a challenge that lasts.
func TestADiscoverChallengeEnds(t *testing.T) {
	test := newEnv(t)
	mine, _ := authtest.New()
	enroll(t, test, test.signIn(t, "alice"), mine)
	finishes(t, test, answer(t, mine, sealedFor(t, test, time.Minute)), 200)
	late := answer(t, mine, sealedFor(t, test, -5*time.Second))
	finishes(t, test, late, 400)
	passkey.SetNow(test.h, func() time.Time {
		return time.Now().Add(-time.Minute)
	})
	finishes(t, test, late, 400)
	passkey.SetNow(test.h, time.Now)
	for _, left := range []time.Duration{time.Hour, 8000 * 24 * time.Hour} {
		finishes(t, test, answer(t, mine, sealedFor(t, test, left)), 400)
	}
}

// A spent challenge is kept until it has long ended by the database's clock,
// whatever the time Sweep is told.
func TestSweepKeepsASpentChallengeUntilItHasLongEnded(t *testing.T) {
	test := newEnv(t)
	mine, _ := authtest.New()
	enroll(t, test, test.signIn(t, "alice"), mine)
	body := answer(t, mine, discoverChallenge(t, test))
	finishes(t, test, body, 200)
	_, err := test.db.Exec(`INSERT INTO passkey_discover_spent
		(challenge, expires) VALUES ('00', unixepoch() - 3600)`)
	if err != nil {
		t.Fatal(err)
	}
	if err := passkey.Sweep(
		test.db, time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if rows := spentRows(t, test); rows != 1 {
		t.Errorf("%d are kept, want the one just spent", rows)
	}
	finishes(t, test, body, 400)
}

// An authenticator's id for a credential is at most 1,023 bytes long.
func TestDiscoverRefusesAnEndlessCredentialID(t *testing.T) {
	var why error
	test := newEnvWith(t, func(config *passkey.Config) {
		config.Refused = func(_ *http.Request, err error) { why = err }
	})
	stranger, _ := authtest.New()
	body := answer(t, stranger, discoverChallenge(t, test))
	body["id"] = b64(make([]byte, 1024))
	finishes(t, test, body, 400)
	if why == nil || why.Error() != "credential id is too long" {
		t.Errorf("refused for %v, want the length of the id", why)
	}
}

// A restart, or a second process, between the two requests changes nothing.
func TestAnotherProcessTakesADiscoverChallenge(t *testing.T) {
	test := newEnv(t)
	mine, _ := authtest.New()
	enroll(t, test, test.signIn(t, "alice"), mine)
	challenge := discoverChallenge(t, test)
	other, err := passkey.New(passkey.Config{
		Sessions: test.sess, DB: test.db, Origin: testOrigin})
	if err != nil {
		t.Fatal(err)
	}
	body := answer(t, mine, challenge)
	if got := postJSON(t, other.DiscoverFinish, nil, body); got.Code != 200 {
		t.Errorf("another process = %d %s, want 200", got.Code, got.Body)
	}
	finishes(t, test, body, 400)
}
