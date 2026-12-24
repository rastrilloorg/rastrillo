package password_test

import (
	"context"
	"database/sql"
	"net/http"
	"net/http/httptest"
	"testing"

	"amadan.net/rastrillo/rastrillo/password"
)

// tries is more than either budget holds, sent at the same time.
const tries = 24

// waiter holds each call to the app's store until every request has
// either reached it or been answered, so all of them are under way at
// once without any sleep.
type waiter struct {
	reached chan struct{}
	open    chan struct{}
}

func newWaiter() waiter {
	return waiter{reached: make(chan struct{}, tries),
		open: make(chan struct{})}
}

func (gate waiter) wait() {
	gate.reached <- struct{}{}
	<-gate.open
}

// atOnce sends tries requests together and counts the statuses. An answer
// that comes before the gate opens counts as one of them, whatever it says.
func (gate waiter) atOnce(
	handler http.HandlerFunc, request func() *http.Request,
) map[int]int {
	statuses := make(chan int, tries)
	for range tries {
		go func() {
			response := httptest.NewRecorder()
			handler(response, request())
			statuses <- response.Code
		}()
	}
	counted, answered := map[int]int{}, 0
	for range tries {
		select {
		case <-gate.reached:
		case status := <-statuses:
			counted[status]++
			answered++
		}
	}
	close(gate.open)
	for ; answered < tries; answered++ {
		counted[<-statuses]++
	}
	return counted
}

func TestWrongPasswordsSentAtOnceAreCountedBeforeTheyAreChecked(
	t *testing.T,
) {
	gate := newWaiter()
	env := newTestEnv(t, func(config *password.Config) {
		config.Lookup = func(context.Context, string) (
			int64, string, error,
		) {
			gate.wait()
			return 0, "", sql.ErrNoRows
		}
	})
	counted := gate.atOnce(env.h.Signin, func() *http.Request {
		return signinRequest("ana@example.com", "not-her-password", "")
	})
	checked := counted[http.StatusUnprocessableEntity]
	if checked != 10 || counted[http.StatusTooManyRequests] != tries-10 {
		t.Errorf("%d of %d wrong passwords sent at once were checked, "+
			"want 10 (answers by status: %v)", checked, tries, counted)
	}
}

func TestTakenAddressesSentAtOnceAreCountedBeforeTheyAreLookedUp(
	t *testing.T,
) {
	gate := newWaiter()
	env := newTestEnv(t, func(config *password.Config) {
		config.Create = func(context.Context, string, string) (
			int64, error,
		) {
			gate.wait()
			return 0, errDuplicateEmail
		}
	})
	counted := gate.atOnce(env.h.Signup, func() *http.Request {
		return signupRequest("ana@example.com", "longenoughpw")
	})
	told := counted[http.StatusUnprocessableEntity]
	if told != 10 || counted[http.StatusTooManyRequests] != tries-10 {
		t.Errorf("%d of %d sign-ups sent at once were told the address "+
			"is taken, want 10 (answers by status: %v)", told, tries, counted)
	}
}

// Already true before guesses were counted first, and must stay so: an
// app whose database is down must not pause the people who try.
func TestATryThatWasNeverCheckedCostsNothing(t *testing.T) {
	broken := true
	env := newTestEnv(t, nil)
	hash, _ := password.Hash("s3cretpw")
	_, _ = env.store.create(context.Background(), "ana@example.com", hash)
	env = newTestEnv(t, func(config *password.Config) {
		lookup := env.store.lookup
		config.Lookup = func(ctx context.Context, email string) (
			int64, string, error,
		) {
			if broken {
				return 0, "", sql.ErrConnDone
			}
			return lookup(ctx, email)
		}
	})
	for range tries {
		response := httptest.NewRecorder()
		env.h.Signin(response, signinRequest("ana@example.com", "s3cretpw", ""))
		if response.Code != http.StatusInternalServerError {
			t.Fatalf("status = %d with the store down, want 500",
				response.Code)
		}
	}
	broken = false
	response := httptest.NewRecorder()
	env.h.Signin(response, signinRequest("ana@example.com", "s3cretpw", ""))
	if response.Code != http.StatusSeeOther {
		t.Errorf("status = %d once the store is back, want 303",
			response.Code)
	}
}
