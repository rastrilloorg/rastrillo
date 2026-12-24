package guesslimit

import (
	"fmt"
	"testing"
	"time"
)

const (
	ana = "ana@example.com"
	bea = "bea@example.com"
)

// spend reserves count guesses for key and fails if one is refused.
func spend(
	t *testing.T, limiter *Limiter, key string, count int, now time.Time,
) (last Held) {
	t.Helper()
	for at := range count {
		held, ok := limiter.Reserve(key, now)
		if !ok {
			t.Fatalf("guess %d of %d for %s was refused", at+1, count, key)
		}
		last = held
	}
	return last
}

func TestAKeyIsPausedOnceItsGuessesAreSpent(t *testing.T) {
	limiter, now := New(3, time.Minute), time.Now()
	spend(t, limiter, ana, 3, now)
	if _, ok := limiter.Reserve(ana, now); ok {
		t.Error("a fourth guess was allowed, want 3")
	}
	spend(t, limiter, bea, 1, now)
	if _, ok := limiter.Reserve(ana, now.Add(time.Minute)); !ok {
		t.Error("still paused after the window ended")
	}
}

func TestARefusedGuessIsNotCounted(t *testing.T) {
	limiter, now := New(1, time.Minute), time.Now()
	spend(t, limiter, ana, 1, now)
	limiter.Reserve(ana, now.Add(time.Second))
	if _, ok := limiter.Reserve(ana, now.Add(time.Minute)); !ok {
		t.Error("asking while paused made the pause longer")
	}
}

func TestAReleasedGuessCanBeMadeAgain(t *testing.T) {
	limiter, now := New(2, time.Minute), time.Now()
	last := spend(t, limiter, ana, 2, now)
	limiter.Release(last)
	limiter.Release(last)
	spend(t, limiter, ana, 1, now)
	if _, ok := limiter.Reserve(ana, now); ok {
		t.Error("releasing one guess twice gave back two")
	}
}

func TestAClearedKeyStartsAgain(t *testing.T) {
	limiter, now := New(2, time.Minute), time.Now()
	last := spend(t, limiter, ana, 2, now)
	limiter.Clear(ana)
	limiter.Release(last)
	spend(t, limiter, ana, 2, now)
}

func TestKeysWithOnlyOldGuessesAreForgottenPastTheCap(t *testing.T) {
	limiter, now := New(3, time.Minute), time.Now()
	for at := range keyCap + 1 {
		spend(t, limiter, fmt.Sprintf("guest%d@example.com", at), 1, now)
	}
	spend(t, limiter, ana, 1, now.Add(time.Minute))
	if kept := len(limiter.guesses); kept != 1 {
		t.Errorf("%d keys are kept, want only the new one", kept)
	}
}
