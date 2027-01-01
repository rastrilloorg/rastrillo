package sessions_test

import (
	"errors"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"

	"amadan.net/rastrillo/rastrillo/dialect"
	"amadan.net/rastrillo/rastrillo/internal/servertest"
	"amadan.net/rastrillo/rastrillo/sessions"
)

// copyWhile makes a copy of a new session of subject's while end runs, and
// reports whether the copy signs in afterwards.
func copyWhile(
	t *testing.T, store *sessions.Sessions, subject string,
	end func(session *httptest.ResponseRecorder) error,
) bool {
	t.Helper()
	recorder := httptest.NewRecorder()
	who := sessions.Session{Subject: subject, Method: "password"}
	err := store.SignIn(recorder, httptest.NewRequest("POST", "/", nil), who)
	if err != nil {
		t.Fatal(err)
	}
	carries := withSession(cookieFrom(t, recorder, store.CookieName()))
	var both sync.WaitGroup
	both.Go(func() {
		_, err := store.MintFor(carries, who)
		if err != nil && !errors.Is(err, sessions.ErrNoParent) {
			t.Error(err)
		}
	})
	both.Go(func() {
		if err := end(recorder); err != nil {
			t.Error(err)
		}
	})
	both.Wait()
	// Not Adopt, which takes an error for a session that has ended.
	left, err := store.List(subject)
	if err != nil {
		t.Fatal(err)
	}
	return len(left) > 0
}

// Ending a session ends its copies. One made at the same moment is either
// among them or refused, since nobody could end it later by signing out.
func TestACopyMadeDuringASignOutDoesNotOutliveIt(t *testing.T) {
	store, _ := newTestSessions(t, nil)
	for range 100 {
		if copyWhile(t, store, "ana",
			func(signedIn *httptest.ResponseRecorder) error {
				return store.TrySignOut(httptest.NewRecorder(), withSession(
					cookieFrom(t, signedIn, store.CookieName())))
			}) {
			t.Fatal("the copy still signs in after the original signed out")
		}
	}
}

func TestACopyMadeWhileEverySessionEndsDoesNotOutliveThem(t *testing.T) {
	store, _ := newTestSessions(t, nil)
	for range 100 {
		if copyWhile(t, store, "ana",
			func(*httptest.ResponseRecorder) error {
				_, err := store.RevokeAll("ana")
				return err
			}) {
			t.Fatal("the copy still signs in after RevokeAll")
		}
	}
}

// MySQL's usual comparison takes these for one person.
func TestSubjectsThatLookAlikeAreDifferentPeople(t *testing.T) {
	store, _ := newTestSessions(t, nil)
	alike := []string{"ana", "Ana", "ana ", "aná", strings.Repeat("a", 9000)}
	for _, subject := range alike {
		_, err := store.Mint(sessions.Session{Subject: subject})
		if err != nil {
			t.Fatalf("Mint(%.10q): %v", subject, err)
		}
	}
	for index, subject := range alike {
		listed, err := store.List(subject)
		if err != nil || len(listed) != 1 {
			t.Errorf("List(%.10q) = %d sessions, %v, want 1",
				subject, len(listed), err)
		}
		ended, err := store.RevokeAll(subject)
		if err != nil || ended != 1 {
			t.Errorf("RevokeAll(%.10q), number %d, ended %d, %v, want 1",
				subject, index, ended, err)
		}
	}
}

// What a server could not store would otherwise be found out after the old
// session was ended.
func TestASessionThatCannotBeStoredEndsNone(t *testing.T) {
	store, _ := newTestSessions(t, nil)
	if servertest.Server() == dialect.SQLite {
		t.Skip("SQLite stores any text")
	}
	recorder := httptest.NewRecorder()
	who := sessions.Session{Subject: "ana", Method: "password"}
	request := httptest.NewRequest("POST", "/", nil)
	if err := store.SignIn(recorder, request, who); err != nil {
		t.Fatal(err)
	}
	carries := withSession(cookieFrom(t, recorder, store.CookieName()))
	for name, text := range map[string]string{"a zero byte": "a\x00b",
		"not UTF-8": "a\xff", "too long": strings.Repeat("a", 65536)} {
		subject := sessions.Session{Subject: text, Method: "password"}
		method := sessions.Session{Subject: "ana", Method: text}
		for _, bad := range []sessions.Session{subject, method} {
			_, minted := store.Mint(bad)
			_, copied := store.MintFor(carries, bad)
			for what, err := range map[string]error{"Mint": minted,
				"MintFor": copied, "SignIn": store.SignIn(
					httptest.NewRecorder(), carries, bad)} {
				if !errors.Is(err, sessions.ErrNotStorable) {
					t.Errorf("%s, %s: err = %v", what, name, err)
				}
			}
		}
	}
	if left, err := store.List("ana"); err != nil || len(left) != 1 {
		t.Errorf("ana has %d sessions, %v, want the first",
			len(left), err)
	}
}

// Both a copy and what ends it wait for one lock, held here, and get it in
// the order they came.
func TestACopyAndASignOutTakeTurns(t *testing.T) {
	store, database := newTestSessions(t, nil)
	if servertest.Server() == dialect.SQLite {
		t.Skip("SQLite has one writer")
	}
	for name, test := range map[string]struct {
		copyFirst bool
		want      error
	}{
		"the copy first":     {true, nil},
		"the sign-out first": {false, sessions.ErrNoParent},
	} {
		who := sessions.Session{Subject: name, Method: "password"}
		recorder := httptest.NewRecorder()
		request := httptest.NewRequest("POST", "/", nil)
		if err := store.SignIn(recorder, request, who); err != nil {
			t.Fatal(err)
		}
		carries := withSession(cookieFrom(t, recorder, store.CookieName()))
		copied, ended := make(chan error, 1), make(chan error, 1)
		steps := []func(){
			func() {
				_, err := store.MintFor(carries, who)
				copied <- err
			},
			func() {
				ended <- store.TrySignOut(httptest.NewRecorder(), carries)
			},
		}
		if !test.copyFirst {
			slices.Reverse(steps)
		}
		err := dialect.Exclusive(t.Context(), database,
			[]string{"sessions/" + name}, func(dialect.Tx) error {
				for index, step := range steps {
					go step()
					servertest.Waiting(t, database, index+1, func() bool {
						return len(copied)+len(ended) > 0
					})
				}
				if len(copied)+len(ended) > 0 {
					return errors.New("one did not wait")
				}
				return nil
			})
		if err != nil {
			t.Errorf("%s: %v", name, err)
		}
		if err := <-copied; !errors.Is(err, test.want) {
			t.Errorf("%s: the copy gave %v, want %v", name, err, test.want)
		}
		if err := <-ended; err != nil {
			t.Errorf("%s: the sign-out gave %v", name, err)
		}
		if left, err := store.List(name); err != nil || len(left) != 0 {
			t.Errorf("%s: %d sessions are left, %v", name, len(left), err)
		}
	}
}

// No session has an empty hash. A row that did was once made by hand.
func TestAnEmptyHashEndsNothing(t *testing.T) {
	store, database := newTestSessions(t, nil)
	for _, hash := range []string{"", "a", "b"} {
		_, err := database.Exec(servertest.SQL(t, database,
			`INSERT INTO {sessions} (token_hash, subject, method, auth_time,
			created_at, expires_at) VALUES (?, 'ana', '', '', ?, ?)`),
			hash, "2026-01-01T00:00:00Z", "2099-01-01T00:00:00Z")
		if err != nil {
			t.Fatal(err)
		}
	}
	if err := store.Revoke("ana", ""); !errors.Is(
		err, sessions.ErrNotYours) {
		t.Errorf("Revoke = %v, want ErrNotYours", err)
	}
	var left int
	err := database.QueryRow(servertest.SQL(t, database,
		`SELECT COUNT(*) FROM {sessions}`)).Scan(&left)
	if err != nil || left != 3 {
		t.Errorf("%d sessions are left, %v, want 3", left, err)
	}
}

// With no cookie to keep, every session goes, and that row too.
func TestRevokeOthersWithNoCookieEndsEveryRow(t *testing.T) {
	store, database := newTestSessions(t, nil)
	for _, hash := range []string{"", "a"} {
		_, err := database.Exec(servertest.SQL(t, database,
			`INSERT INTO {sessions} (token_hash, subject, method, auth_time,
			created_at, expires_at) VALUES (?, 'ana', '', '', ?, ?)`),
			hash, "2026-01-01T00:00:00Z", "2099-01-01T00:00:00Z")
		if err != nil {
			t.Fatal(err)
		}
	}
	ended, err := store.RevokeOthers(
		httptest.NewRequest("POST", "/", nil), "ana")
	if err != nil || ended != 2 {
		t.Errorf("RevokeOthers = %d, %v, want 2", ended, err)
	}
}

// A trigger may also undo the change that makes a kept copy nobody's. Then
// the others must not end, or one of them could still sign it out.
func TestACopyThatCannotBeMadeNobodysIsAnError(t *testing.T) {
	store, database := newTestSessions(t, nil)
	drop := ""
	switch servertest.Server() {
	case dialect.SQLite:
		drop = `CREATE TRIGGER keep BEFORE UPDATE ON sessions
			BEGIN SELECT RAISE(IGNORE); END`
	case dialect.Postgres:
		drop = `CREATE FUNCTION keep() RETURNS trigger LANGUAGE plpgsql
			AS $$ BEGIN RETURN NULL; END $$;
			CREATE TRIGGER keep BEFORE UPDATE ON rastrillo_sessions
			FOR EACH ROW EXECUTE FUNCTION keep()`
	default:
		drop = `CREATE TRIGGER keep BEFORE UPDATE ON rastrillo_sessions
			FOR EACH ROW SET NEW.parent_hash = OLD.parent_hash`
	}
	original := signedIn(t, store)
	kept := mintFrom(t, store, original)
	if _, err := database.Exec(drop); err != nil {
		t.Fatal(err)
	}
	if _, err := store.RevokeOthers(withSession(kept), "7"); err == nil {
		t.Error("RevokeOthers kept a copy that is still one")
	}
	if !alive(store, original) || !alive(store, kept) {
		t.Error("RevokeOthers failed, and ended a session")
	}
}

// Something of the app's own on the table may stop a write. Then nobody
// was signed in, or out.
func TestAWriteThatDidNothingIsAnError(t *testing.T) {
	store, database := newTestSessions(t, nil)
	if servertest.Server() != dialect.Postgres {
		t.Skip("only a Postgres trigger can drop a write")
	}
	who := sessions.Session{Subject: "ana", Method: "password"}
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest("POST", "/", nil)
	if err := store.SignIn(recorder, request, who); err != nil {
		t.Fatal(err)
	}
	carries := withSession(cookieFrom(t, recorder, store.CookieName()))
	if _, err := store.MintFor(carries, who); err != nil {
		t.Fatal(err)
	}
	// It keeps what is no copy, so that some of each delete is done.
	_, err := database.Exec(`CREATE FUNCTION keep() RETURNS trigger
		LANGUAGE plpgsql AS $$ BEGIN
			IF TG_OP = 'DELETE' AND OLD.parent_hash <> '' THEN
				RETURN OLD;
			END IF;
			RETURN NULL;
		END $$;
		CREATE TRIGGER keep BEFORE INSERT OR DELETE ON rastrillo_sessions
		FOR EACH ROW EXECUTE FUNCTION keep()`)
	if err != nil {
		t.Fatal(err)
	}
	hash, _ := store.Hash(carries)
	if _, err := database.Exec(
		`DELETE FROM rastrillo_sessions WHERE parent_hash <> ''`); err != nil {
		t.Fatal(err)
	}
	if err := store.Revoke("ana", hash); err == nil ||
		errors.Is(err, sessions.ErrNotYours) {
		t.Errorf("Revoke = %v, as if it were not there", err)
	}
	if err := store.Revoke("bob", hash); !errors.Is(
		err, sessions.ErrNotYours) {
		t.Errorf("Revoke of another's = %v, want ErrNotYours", err)
	}
	_, minted := store.Mint(who)
	_, all := store.RevokeAll("ana")
	_, others := store.RevokeOthers(
		httptest.NewRequest("POST", "/", nil), "ana")
	for what, err := range map[string]error{
		"TrySignOut":   store.TrySignOut(httptest.NewRecorder(), carries),
		"Mint":         minted,
		"Revoke":       store.Revoke("ana", hash),
		"RevokeAll":    all,
		"RevokeOthers": others,
	} {
		if err == nil {
			t.Errorf("%s says that it did it", what)
		}
	}
	if left, err := store.List("ana"); err != nil || len(left) != 1 {
		t.Errorf("%d sessions are left, %v, want the one", len(left), err)
	}
}
