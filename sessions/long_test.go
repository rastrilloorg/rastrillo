package sessions_test

import (
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"amadan.net/rastrillo/rastrillo/dialect"
	"amadan.net/rastrillo/rastrillo/internal/servertest"
	"amadan.net/rastrillo/rastrillo/sessions"
)

// storeMany writes count sessions of subject 7 that end when ends says.
// Their tokens are name and a number, from 0.
func storeMany(
	t *testing.T, database *sql.DB, name string, count int,
	ends func(number int) time.Time,
) {
	t.Helper()
	for from := 0; from < count; from += 200 {
		var rows []string
		var values []any
		for number := from; number < min(from+200, count); number++ {
			rows = append(rows, "(?, '7', ?, ?)")
			values = append(values,
				sessions.HashToken(fmt.Sprint(name, number)),
				"2026-01-01T00:00:00Z",
				ends(number).UTC().Format(time.RFC3339))
		}
		_, err := database.Exec(servertest.SQL(t, database,
			`INSERT INTO {sessions} (token_hash, subject, created_at,
			expires_at) VALUES `+strings.Join(rows, ", ")),
			values...)
		if err != nil {
			t.Fatal(err)
		}
	}
}

func rowsLeft(t *testing.T, database *sql.DB) (left int) {
	t.Helper()
	err := database.QueryRow(servertest.SQL(t, database,
		`SELECT COUNT(*) FROM {sessions}`)).Scan(&left)
	if err != nil {
		t.Fatal(err)
	}
	return left
}

// Whoever holds a session can copy it, and then the copy. Without an end to
// that, a sign-out would in the end take longer than anything waits.
func TestAPersonHasOnlySoManyCopies(t *testing.T) {
	if servertest.Server() == dialect.SQLite {
		t.Skip("SQLite has no limit")
	}
	for name, chained := range map[string]bool{
		"of the session": false, "of copies": true} {
		t.Run(name, func(t *testing.T) { copyUntilRefused(t, chained) })
	}
}

func copyUntilRefused(t *testing.T, chained bool) {
	store, database := newTestSessions(t, nil)
	signIn := func(who sessions.Session) *http.Cookie {
		recorder := httptest.NewRecorder()
		request := httptest.NewRequest("POST", "/", nil)
		if err := store.SignIn(recorder, request, who); err != nil {
			t.Fatal(err)
		}
		return cookieFrom(t, recorder, store.CookieName())
	}
	who := sessions.Session{Subject: "ana", Method: "password"}
	first := signIn(who)
	next, made := *first, 0
	for ; made < 520; made++ {
		token, err := store.MintFor(withSession(&next), who)
		if errors.Is(err, sessions.ErrNoParent) {
			t.Fatal("the last copy is not a session")
		}
		if err != nil {
			break
		}
		if chained {
			next.Value = token
		}
	}
	if made != 500 {
		t.Errorf("there are %d copies, want 500", made)
	}
	gone := &http.Cookie{Name: store.CookieName(), Value: "gone"}
	_, err := store.MintFor(withSession(gone), who)
	if !errors.Is(err, sessions.ErrNoParent) {
		t.Errorf("a copy of no session gives %v, want ErrNoParent", err)
	}
	bob := sessions.Session{Subject: "bob", Method: "password"}
	if _, err := store.MintFor(withSession(signIn(bob)), bob); err != nil {
		t.Errorf("another person cannot copy a session: %v", err)
	}
	if err := store.TrySignOut(
		httptest.NewRecorder(), withSession(first)); err != nil {
		t.Fatal(err)
	}
	if left := rowsLeft(t, database); left != 2 {
		t.Errorf("%d sessions are left after the sign-out, want bob's", left)
	}
	if _, err := store.MintFor(withSession(signIn(who)), who); err != nil {
		t.Errorf("a new session cannot be copied: %v", err)
	}
}

// All the copies of one session end in the same second.
func TestASweepOfOneSecondIsDoneInParts(t *testing.T) {
	store, database := sweepSessions(t)
	if servertest.Server() == dialect.SQLite {
		t.Skip("SQLite sweeps with one statement")
	}
	ended := func(int) time.Time { return sweepTime.Add(-time.Minute) }
	storeMany(t, database, "old", 1700, ended)
	storeRow(t, database, "live", "old7", sweepTime.Add(time.Hour))
	// The one that is deleted last, whichever it is.
	refuse := servertest.RefuseDelete(t, database, "rastrillo_sessions",
		"token_hash <> '' AND (SELECT COUNT(*) FROM rastrillo_sessions) < 600")
	if err := store.Sweep(sweepTime); err == nil {
		t.Fatal("all could be deleted")
	}
	if left := rowsLeft(t, database); left > 1000 {
		t.Errorf("%d sessions are left, want what came first deleted", left)
	}
	refuse()
	if err := store.Sweep(sweepTime); err != nil {
		t.Fatal(err)
	}
	if left := rowsLeft(t, database); left != 2 {
		t.Errorf("%d sessions are left, want the live one and its own", left)
	}
}

// A sweep in one piece would hold its locks for as long as a backlog takes,
// and do nothing at all when it runs out of time.
func TestASweepIsDoneInParts(t *testing.T) {
	store, database := sweepSessions(t)
	if servertest.Server() == dialect.SQLite {
		t.Skip("SQLite sweeps with one statement")
	}
	storeMany(t, database, "old", 1700, func(number int) time.Time {
		// Some hundreds end in the same second.
		return sweepTime.Add(time.Duration(number/300-10) * time.Minute)
	})
	storeMany(t, database, "last", 1, func(int) time.Time {
		return sweepTime.Add(-time.Second)
	})
	refuse := servertest.RefuseDelete(t, database, "rastrillo_sessions",
		"token_hash = '"+sessions.HashToken("last0")+"'")
	if err := store.Sweep(sweepTime); err == nil {
		t.Fatal("the last session could be deleted")
	}
	if left := rowsLeft(t, database); left > 1000 {
		t.Errorf("%d sessions are left, want what came first deleted", left)
	}
	refuse()
	if err := store.Sweep(sweepTime); err != nil {
		t.Fatal(err)
	}
	if left := rowsLeft(t, database); left != 0 {
		t.Errorf("%d sessions are left, want none", left)
	}
}

// Nothing waits for ever for a lock that another has, whoever is waiting.
func TestSessionsDoNotWaitForEver(t *testing.T) {
	store, database := newTestSessions(t, nil)
	if servertest.Server() == dialect.SQLite {
		t.Skip("SQLite has a busy timeout of its own")
	}
	who := sessions.Session{Subject: "ana", Method: "password"}
	recorder := httptest.NewRecorder()
	request := withSession(&http.Cookie{Name: "other", Value: "x"})
	if err := store.SignIn(recorder, request, who); err != nil {
		t.Fatal(err)
	}
	carries := withSession(cookieFrom(t, recorder, store.CookieName()))
	hash, _ := store.Hash(carries)
	conn, err := database.Conn(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	lock, unlock := `LOCK TABLES rastrillo_sessions WRITE`, `UNLOCK TABLES`
	if servertest.Server() == dialect.Postgres {
		lock, unlock = `BEGIN; LOCK TABLE rastrillo_sessions`, `ROLLBACK`
	}
	if _, err := conn.ExecContext(t.Context(), lock); err != nil {
		t.Fatal(err)
	}
	defer conn.ExecContext(t.Context(), unlock)
	servertest.Patience(t, 300*time.Millisecond)
	for what, run := range map[string]func() error{
		"Mint": func() error { _, err := store.Mint(who); return err },
		"MintFor": func() error {
			_, err := store.MintFor(carries, who)
			return err
		},
		"SignIn": func() error {
			return store.SignIn(httptest.NewRecorder(), carries, who)
		},
		"TrySignOut": func() error {
			return store.TrySignOut(httptest.NewRecorder(), carries)
		},
		"List":   func() error { _, err := store.List("ana"); return err },
		"Revoke": func() error { return store.Revoke("ana", hash) },
		"RevokeAll": func() error {
			_, err := store.RevokeAll("ana")
			return err
		},
		"Sweep": func() error { return store.Sweep(time.Now()) },
		"From": func() error {
			if _, ok := store.From(carries); ok {
				return nil
			}
			return sql.ErrNoRows
		},
	} {
		done := make(chan error, 1)
		go func() { done <- run() }()
		select {
		case err := <-done:
			if err == nil {
				t.Errorf("%s went past the lock", what)
			}
		case <-time.After(15 * time.Second):
			t.Fatalf("%s still waits", what)
		}
	}
}
