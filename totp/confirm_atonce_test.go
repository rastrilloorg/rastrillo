package totp_test

import (
	"context"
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
	answers := make(chan bool, held+1)
	confirm := func(code string) {
		confirmed, _ := env.h.Confirm("ana", code)
		answers <- confirmed
	}
	waited := env.db.Stats().WaitCount
	for range held {
		go confirm("not a code")
	}
	for env.db.Stats().WaitCount < waited+held {
		runtime.Gosched()
	}
	go confirm(right)
	for env.db.Stats().WaitCount == waited+held && len(answers) == 0 {
		runtime.Gosched()
	}
	if err := only.Close(); err != nil {
		t.Fatal(err)
	}
	for range held + 1 {
		if <-answers {
			t.Error("an eleventh code was checked while ten were " +
				"still being checked, want it refused")
		}
	}
}
