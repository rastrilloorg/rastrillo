package totp_test

import (
	"context"
	"database/sql"
	"runtime"
	"testing"
	"time"

	"amadan.net/rastrillo/rastrillo/totp"
)

// Ten wrong codes are held at the database, checked but not answered. The
// budget is spent by then, so the eleventh is refused, right or not.
func TestCodesSentAtOnceAreCountedBeforeTheyAreChecked(t *testing.T) {
	const held = 10
	env := newEnv(t)
	enrolment, err := env.h.Begin("ana", "ana@example.com")
	if err != nil {
		t.Fatal(err)
	}
	right, err := totp.Code(enrolment.Key, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	only, err := env.db.Conn(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	// Closing it twice is an error nobody needs; not closing it hangs the
	// database's own close when the test has failed.
	t.Cleanup(func() { _ = only.Close() })
	answers := make(chan confirmed, held+1)
	confirm := func(code string) {
		right, err := env.h.Confirm("ana", code)
		answers <- confirmed{right, err}
	}
	waited := env.db.Stats().WaitCount
	for range held {
		go confirm("not a code")
	}
	until(t, env.db, "ten codes to be at the database", func() bool {
		return env.db.Stats().WaitCount >= waited+held
	})
	go confirm(right)
	until(t, env.db, "the eleventh to be answered or checked", func() bool {
		return env.db.Stats().WaitCount > waited+held || len(answers) > 0
	})
	if err := only.Close(); err != nil {
		t.Fatal(err)
	}
	for range held + 1 {
		answer := <-answers
		if answer.err != nil {
			t.Errorf("Confirm: %v", answer.err)
		}
		if answer.right {
			t.Error("an eleventh code was checked while ten were " +
				"still being checked, want it refused")
		}
	}
}

// confirmed is what one Confirm returned.
type confirmed struct {
	right bool
	err   error
}

// until waits for done, and gives up after ten seconds with what the
// database's connections were doing.
func until(
	t *testing.T, database *sql.DB, what string, done func() bool,
) {
	t.Helper()
	for limit := time.Now().Add(10 * time.Second); !done(); {
		if time.Now().After(limit) {
			t.Fatalf("waited 10s for %s: %+v", what, database.Stats())
		}
		runtime.Gosched()
	}
}
