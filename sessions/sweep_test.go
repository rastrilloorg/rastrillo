package sessions_test

import (
	"database/sql"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"amadan.net/rastrillo/rastrillo/internal/servertest"
	"amadan.net/rastrillo/rastrillo/sessions"
)

// storeRow writes a session for the token name, a copy of parent's unless
// parent is empty. MintFor never lets a copy outlive its parent, so only
// the app's own SQL or another program makes some of these.
func storeRow(
	t *testing.T, database *sql.DB, name, parent string, ends time.Time,
) {
	t.Helper()
	if parent != "" {
		parent = sessions.HashToken(parent)
	}
	_, err := database.Exec(servertest.SQL(t, database, `INSERT INTO {sessions}
		(token_hash, subject, created_at, expires_at, parent_hash)
		VALUES (?, '7', ?, ?, ?)`), sessions.HashToken(name),
		ends.Add(-time.Hour).UTC().Format(time.RFC3339),
		ends.UTC().Format(time.RFC3339), parent)
	if err != nil {
		t.Fatal(err)
	}
}

// sweepTime is the clock of the store and of its rows alike, so that no
// session ends between the sweep and the look at what it left.
var sweepTime = time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)

func sweepSessions(t *testing.T) (*sessions.Sessions, *sql.DB) {
	t.Helper()
	return newTestSessions(t, func(config *sessions.Config) {
		config.Now = func() time.Time { return sweepTime }
	})
}

// Signing out finds a copy by the rows between, so clearing one of those
// away would leave the copy signed in.
func TestSigningOutAfterASweepStillReachesEveryCopy(t *testing.T) {
	store, database := sweepSessions(t)
	now := sweepTime
	storeRow(t, database, "laptop", "", now.Add(time.Hour))
	storeRow(t, database, "ended", "laptop", now.Add(-time.Hour))
	storeRow(t, database, "ended too", "ended", now.Add(-time.Hour))
	storeRow(t, database, "vault", "ended too", now.Add(time.Hour))
	if err := store.Sweep(now); err != nil {
		t.Fatal(err)
	}
	cookie := func(name string) *http.Request {
		return withSession(
			&http.Cookie{Name: store.CookieName(), Value: name})
	}
	if _, ok := store.From(cookie("ended")); ok {
		t.Error("a session that ended signs in because its row was kept")
	}
	if _, ok := store.From(cookie("vault")); !ok {
		t.Fatal("the sweep ended a session that was live")
	}
	store.SignOut(httptest.NewRecorder(), cookie("laptop"))
	if _, ok := store.From(cookie("vault")); ok {
		t.Error("the copy still signs in after the original signed out")
	}
}

// An ended session with only ended copies joins nothing, and a sweep that
// kept those would never clear them all.
func TestSweepDeletesEndedSessionsWhoseCopiesEndedToo(t *testing.T) {
	store, database := sweepSessions(t)
	now := sweepTime
	storeRow(t, database, "live", "", now.Add(time.Hour))
	storeRow(t, database, "ended", "", now.Add(-time.Hour))
	storeRow(t, database, "ended copy", "ended", now.Add(-time.Hour))
	storeRow(t, database, "copy of live", "live", now.Add(-time.Hour))
	if err := store.Sweep(now); err != nil {
		t.Fatal(err)
	}
	var left int
	var one string
	err := database.QueryRow(servertest.SQL(t, database,
		"SELECT COUNT(*), MIN(token_hash) FROM {sessions}")).Scan(&left, &one)
	if err != nil {
		t.Fatal(err)
	}
	if left != 1 || one != sessions.HashToken("live") {
		t.Errorf("%d rows left, %q among them; want only the live session",
			left, one)
	}
}
