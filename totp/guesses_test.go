package totp_test

import (
	"errors"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"amadan.net/rastrillo/rastrillo/sessions"
	"amadan.net/rastrillo/rastrillo/totp"
)

// Whoever holds the first factor can open half-sessions without end,
// so five guesses each would be no budget at all: the subject's own
// budget spans them, and a fresh half-session buys no fresh guesses.
func TestASubjectsCodeGuessesAreBoundedAcrossHalfSessions(t *testing.T) {
	rig := newEnv(t)
	key := enrol(t, rig, "ana")
	first := sessions.Session{Subject: "ana", Method: "password"}
	checked := 0
	for range 20 {
		pending := hold(t, rig, first, "")
		for range 5 {
			response := postForm(t, rig.h.SignIn, pending,
				url.Values{"code": {"000000"}})
			if !strings.HasSuffix(response.Header().Get("Location"), "=wait") {
				checked++
			}
		}
	}
	next, err := totp.Code(key, time.Now().Add(period))
	if err != nil {
		t.Fatal(err)
	}
	response := postForm(t, rig.h.SignIn, hold(t, rig, first, ""),
		url.Values{"code": {next}})
	if _, ok := sessionFrom(t, rig, response); ok || checked > 5 {
		t.Fatalf("%d of 100 wrong codes were checked for one subject, "+
			"and the next half-session completed: %v", checked, ok)
	}
	got := response.Header().Get("Location")
	if got != "/signin/confirm?totp=wait" {
		t.Fatalf("a guess past the budget went to %q, want ?totp=wait", got)
	}
}

// The budget slows and never locks: once a guess is due again the
// owner's right code signs her in, however many wrong ones came first.
func TestASlowedSubjectSignsInOnceAGuessIsDue(t *testing.T) {
	rig := newEnv(t)
	key := enrol(t, rig, "ana")
	first := sessions.Session{Subject: "ana", Method: "password"}
	for range 30 {
		postForm(t, rig.h.SignIn, hold(t, rig, first, ""),
			url.Values{"code": {"000000"}})
	}
	rig.clock.now = rig.clock.now.Add(20 * time.Minute)
	next, _ := totp.Code(key, time.Now().Add(period))
	response := postForm(t, rig.h.SignIn, hold(t, rig, first, ""),
		url.Values{"code": {next}})
	if _, ok := sessionFrom(t, rig, response); !ok {
		t.Fatalf("twenty minutes on, the right code went to %q",
			response.Header().Get("Location"))
	}
}

// A right code gives its guess back, so an owner is never slowed by
// her own sign-ins: four misses and a right code leave the fifth miss
// still checked.
func TestARightCodeCostsNoGuess(t *testing.T) {
	rig := newEnv(t)
	key := enrol(t, rig, "ana")
	for range 4 {
		if _, err := rig.h.Check("ana", "000000"); err != nil {
			t.Fatal(err)
		}
	}
	next, _ := totp.Code(key, time.Now().Add(period))
	if ok, err := rig.h.Check("ana", next); !ok || err != nil {
		t.Fatalf("the right code: %v, %v", ok, err)
	}
	if _, err := rig.h.Check("ana", "000000"); err != nil {
		t.Fatalf("the miss after a right code: %v, want it checked", err)
	}
}

// Parallel guesses on one half-session must each see the others: five
// are checked, never more.
func TestParallelGuessesOnOneHalfSessionCheckFiveAtMost(t *testing.T) {
	rig := newEnv(t)
	enrol(t, rig, "ana")
	pending := hold(t, rig,
		sessions.Session{Subject: "ana", Method: "password"}, "")
	const parallel = 64
	var lock sync.Mutex
	checked := 0
	var start, done sync.WaitGroup
	start.Add(1)
	for range parallel {
		done.Add(1)
		go func() {
			defer done.Done()
			start.Wait()
			response := postForm(t, rig.h.SignIn, pending,
				url.Values{"code": {"000000"}})
			location := response.Header().Get("Location")
			if response.Code == http.StatusSeeOther &&
				strings.HasSuffix(location, "=failed") {
				lock.Lock()
				checked++
				lock.Unlock()
			}
		}()
	}
	start.Done()
	done.Wait()
	if checked > 5 {
		t.Fatalf("%d guesses checked on one half-session, want at most 5",
			checked)
	}
}

// Sweep forgets only budgets that are full again.
func TestSweepForgetsOnlyFullBudgets(t *testing.T) {
	rig := newEnv(t)
	enrol(t, rig, "ana")
	if _, err := rig.h.Check("ana", "000000"); err != nil {
		t.Fatal(err)
	}
	count := func() (rows int) {
		t.Helper()
		err := rig.db.QueryRow(`SELECT COUNT(*) FROM totp_guesses`).Scan(&rows)
		if err != nil {
			t.Fatal(err)
		}
		return rows
	}
	if err := rig.h.Sweep(rig.clock.now); err != nil || count() != 1 {
		t.Fatalf("a sweep at once left %d budgets (%v), want 1", count(), err)
	}
	later := rig.clock.now.Add(20 * time.Minute)
	if err := rig.h.Sweep(later); err != nil || count() != 0 {
		t.Fatalf("a sweep once full left %d budgets (%v), want 0", count(),
			err)
	}
}

// A code the subject's budget has no room for is never checked, so it
// costs the half-session none of its five: the owner can wait and try
// again, or use a recovery code, in the same half-session.
func TestASlowedCodeCostsTheHalfSessionNothing(t *testing.T) {
	rig := newEnv(t)
	enrol(t, rig, "ana")
	for range 5 {
		if _, err := rig.h.Check("ana", "000000"); err != nil {
			t.Fatal(err)
		}
	}
	pending := hold(t, rig,
		sessions.Session{Subject: "ana", Method: "password"}, "")
	for attempt := range 8 {
		response := postForm(t, rig.h.SignIn, pending,
			url.Values{"code": {"000000"}})
		got := response.Header().Get("Location")
		if got != "/signin/confirm?totp=wait" {
			t.Fatalf("slowed attempt %d went to %q, want ?totp=wait",
				attempt+1, got)
		}
	}
}

// No caller can give a subject a second budget by naming another
// account: CheckAs names one only for no subject.
func TestCheckAsKeepsTheSubjectsBudget(t *testing.T) {
	rig := newEnv(t)
	enrol(t, rig, "ana")
	for range 5 {
		if _, err := rig.h.Check("ana", "000000"); err != nil {
			t.Fatal(err)
		}
	}
	_, err := rig.h.CheckAs("ana@example.com", "ana", "000000")
	if !errors.Is(err, totp.ErrSlowed) {
		t.Fatalf("CheckAs under another account name: %v, want "+
			"ErrSlowed", err)
	}
}
