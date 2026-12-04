package ratelimit_test

import (
	"context"
	"os"
	"sync"
	"testing"
	"time"

	"amadan.net/rastrillo/rastrillo/dbtest"
	"amadan.net/rastrillo/rastrillo/ratelimit"
)

var schema = dbtest.FromSet(ratelimit.Schema)

func TestMain(run *testing.M) {
	code := run.Run()
	schema.Remove()
	os.Exit(code)
}

func newLimiter(t *testing.T) *ratelimit.Limiter {
	t.Helper()
	limiter, err := ratelimit.New(schema.Open(t), time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	return limiter
}

func take(
	t *testing.T, limiter *ratelimit.Limiter, now time.Time,
	budgets ...ratelimit.Budget,
) bool {
	t.Helper()
	allowed, err := limiter.Take(context.Background(), now, budgets...)
	if err != nil {
		t.Fatal(err)
	}
	return allowed
}

// One client posting to a public form spends its own budget, and the
// next client still gets through to the same target.
func TestAClientPastItsBudgetLeavesRoomForOthers(t *testing.T) {
	limiter, now := newLimiter(t), time.Now()
	team := ratelimit.Budget{Key: "team:1", Limit: 10}
	for range 3 {
		take(t, limiter, now, ratelimit.Budget{Key: "ip:192.0.2.1",
			Limit: 3}, team)
	}
	if take(t, limiter, now,
		ratelimit.Budget{Key: "ip:192.0.2.1", Limit: 3}, team) {
		t.Error("a fourth request from one client was let through")
	}
	if !take(t, limiter, now,
		ratelimit.Budget{Key: "ip:198.51.100.7", Limit: 3}, team) {
		t.Error("another client was refused after the first spent " +
			"its own budget")
	}
}

// A request refused by one budget counts against none, so a spent
// client cannot use up a target's budget by being refused.
func TestARefusedRequestCountsAgainstNoBudget(t *testing.T) {
	limiter, now := newLimiter(t), time.Now()
	spent := ratelimit.Budget{Key: "ip:192.0.2.1", Limit: 0}
	team := ratelimit.Budget{Key: "team:1", Limit: 1}
	if take(t, limiter, now, spent, team) {
		t.Fatal("a spent budget let a request through")
	}
	if !take(t, limiter, now, team) {
		t.Error("the refused request counted against the team")
	}
}

// Requests racing in parallel each see the others, so no more than the
// budget get through.
func TestParallelRequestsGetOnlyTheBudget(t *testing.T) {
	limiter, now := newLimiter(t), time.Now()
	var (
		group   sync.WaitGroup
		lock    sync.Mutex
		allowed int
	)
	for range 20 {
		group.Go(func() {
			ok, err := limiter.Take(context.Background(), now,
				ratelimit.Budget{Key: "team:1", Limit: 5})
			if err != nil {
				t.Error(err)
			}
			if ok {
				lock.Lock()
				allowed++
				lock.Unlock()
			}
		})
	}
	group.Wait()
	if allowed != 5 {
		t.Errorf("%d parallel requests got through, want 5", allowed)
	}
}

// Counts last one window: after it the client may post again, and
// Sweep deletes what no longer counts.
func TestTheWindowEndsTheRefusal(t *testing.T) {
	limiter, now := newLimiter(t), time.Now()
	client := ratelimit.Budget{Key: "ip:192.0.2.1", Limit: 1}
	take(t, limiter, now, client)
	if take(t, limiter, now.Add(time.Hour-time.Second), client) {
		t.Error("a second request within the window was let through")
	}
	later := now.Add(time.Hour + time.Second)
	if err := limiter.Sweep(context.Background(), later); err != nil {
		t.Fatal(err)
	}
	if !take(t, limiter, later, client) {
		t.Error("a request after the window was refused")
	}
}

// Limiters of different windows share one table. A short window's
// Sweep deletes its own expired counts and leaves a daily budget whole,
// whichever limiter sweeps.
func TestAShortSweepKeepsALongerWindowsCounts(t *testing.T) {
	database, now := schema.Open(t), time.Now()
	hourly, err := ratelimit.New(database, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	daily, err := ratelimit.New(database, 24*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	hour := ratelimit.Budget{Key: "hour:ip:192.0.2.1", Limit: 1}
	day := ratelimit.Budget{Key: "day:ip:192.0.2.1", Limit: 1}
	take(t, hourly, now, hour)
	take(t, daily, now, day)
	later := now.Add(2 * time.Hour)
	for _, limiter := range []*ratelimit.Limiter{hourly, daily} {
		if err := limiter.Sweep(context.Background(), later); err != nil {
			t.Fatal(err)
		}
	}
	if take(t, daily, later, day) {
		t.Error("an hourly sweep emptied the daily budget")
	}
	var left int
	err = database.QueryRow(`SELECT COUNT(*) FROM ratelimit_hits
		WHERE bucket = ?`, hour.Key).Scan(&left)
	if err != nil {
		t.Fatal(err)
	}
	if left != 0 {
		t.Errorf("%d hourly counts outlived their window", left)
	}
}

// A count written before the expires column has no end of its own, so
// Sweep deletes it by the sweeping limiter's window, as it did before.
func TestSweepDeletesACountFromBeforeExpires(t *testing.T) {
	database, now := schema.Open(t), time.Now()
	_, err := database.Exec(`INSERT INTO ratelimit_hits
		(bucket, at, attempt) VALUES ('ip:192.0.2.1', ?, 'old')`,
		now.Add(-2*time.Hour).UTC().Format(
			"2006-01-02T15:04:05.000000000Z"))
	if err != nil {
		t.Fatal(err)
	}
	limiter, err := ratelimit.New(database, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if err := limiter.Sweep(context.Background(), now); err != nil {
		t.Fatal(err)
	}
	var left int
	err = database.QueryRow(`SELECT COUNT(*) FROM ratelimit_hits`).
		Scan(&left)
	if err != nil || left != 0 {
		t.Errorf("%d counts from before expires outlived the window "+
			"(%v)", left, err)
	}
}

// A window of zero would count nothing and let every request through.
func TestNewRefusesAWindowOfZero(t *testing.T) {
	if _, err := ratelimit.New(schema.Open(t), 0); err == nil {
		t.Error("New took a window of zero")
	}
}
