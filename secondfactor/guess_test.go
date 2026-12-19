package secondfactor_test

import (
	"errors"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"

	"amadan.net/rastrillo/rastrillo/secondfactor"
	"amadan.net/rastrillo/rastrillo/sessions"
)

// Guesses racing on one half-session each see the others before
// anything is checked, so five are checked however many arrive at once.
func TestRacingGuessesCheckFiveAtMost(t *testing.T) {
	rig := newEnv(t)
	rig.f.enrolled["42"] = true
	_, cookie := hold(t, rig,
		sessions.Session{Subject: "42", Method: "password"}, "")
	pending, _ := rig.g.Pending(withPending(cookie))
	var checked atomic.Int32
	var start, done sync.WaitGroup
	start.Add(1)
	for range 64 {
		done.Add(1)
		go func() {
			defer done.Done()
			start.Wait()
			_, _ = rig.g.Guess(httptest.NewRecorder(), pending,
				func() (bool, error) {
					checked.Add(1)
					return false, nil
				})
		}()
	}
	start.Done()
	done.Wait()
	if got := checked.Load(); got > 5 {
		t.Fatalf("%d guesses were checked on one half-session, want 5", got)
	}
}

// A half-session holds five guesses, right or wrong: a sixth is
// refused unchecked and ends it.
func TestAHalfSessionHoldsFiveGuesses(t *testing.T) {
	rig := newEnv(t)
	rig.f.enrolled["42"] = true
	_, cookie := hold(t, rig,
		sessions.Session{Subject: "42", Method: "password"}, "")
	pending, _ := rig.g.Pending(withPending(cookie))
	miss := func() (bool, error) { return false, nil }
	for guess := 1; guess < 5; guess++ {
		_, err := rig.g.Guess(httptest.NewRecorder(), pending, miss)
		if err != nil {
			t.Fatalf("miss %d: %v, want nil", guess, err)
		}
	}
	right := func() (bool, error) { return true, nil }
	if ok, err := rig.g.Guess(httptest.NewRecorder(), pending, right); !ok ||
		err != nil {
		t.Fatalf("a right fifth guess: %v, %v", ok, err)
	}
	_, err := rig.g.Guess(httptest.NewRecorder(), pending, miss)
	if !errors.Is(err, secondfactor.ErrExhausted) {
		t.Fatalf("a sixth guess: %v, want ErrExhausted", err)
	}
	if _, ok := rig.g.Pending(withPending(cookie)); ok {
		t.Fatal("an exhausted half-session still resolves")
	}
}

// Complete consumes only a live half-session: one that expired between
// Pending and Complete mints nothing.
func TestCompleteRefusesAnExpiredHalfSession(t *testing.T) {
	rig := newEnv(t)
	rig.f.enrolled["42"] = true
	_, cookie := hold(t, rig,
		sessions.Session{Subject: "42", Method: "password"}, "")
	pending, _ := rig.g.Pending(withPending(cookie))
	_, err := rig.db.Exec(`UPDATE secondfactor_pending
		SET expires_at = '2000-01-01T00:00:00Z'`)
	if err != nil {
		t.Fatal(err)
	}
	response := httptest.NewRecorder()
	err = rig.g.Complete(response, withPending(cookie), pending, "totp")
	if !errors.Is(err, secondfactor.ErrConsumed) {
		t.Fatalf("Complete on an expired half-session: %v, want "+
			"ErrConsumed", err)
	}
}
