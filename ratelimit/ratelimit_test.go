package ratelimit_test

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"amadan.net/rastrillo/rastrillo/dialect"
	"amadan.net/rastrillo/rastrillo/internal/servertest"
	"amadan.net/rastrillo/rastrillo/migrate"
	"amadan.net/rastrillo/rastrillo/ratelimit"
)

func openDatabase(t *testing.T) *sql.DB {
	t.Helper()
	database := servertest.Open(t)
	_, err := migrate.Apply(context.Background(), migrate.Pool(database),
		ratelimit.Schema)
	if err != nil {
		t.Fatal(err)
	}
	return database
}

func newLimiter(t *testing.T) *ratelimit.Limiter {
	t.Helper()
	limiter, err := ratelimit.New(openDatabase(t), time.Hour)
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

// Clients with budgets of their own may share one.
func TestParallelClientsShareABudget(t *testing.T) {
	limiter, now := newLimiter(t), time.Now()
	var group sync.WaitGroup
	var allowed atomic.Int64
	for client := range 20 {
		group.Go(func() {
			ok, err := limiter.Take(context.Background(), now,
				ratelimit.Budget{Key: fmt.Sprint("ip:", client), Limit: 5},
				ratelimit.Budget{Key: "team:1", Limit: 1})
			if err != nil {
				t.Error(err)
			}
			if ok {
				allowed.Add(1)
			}
		})
	}
	group.Wait()
	if allowed.Load() != 1 {
		t.Errorf("%d clients got through, want 1", allowed.Load())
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
	database, now := openDatabase(t), time.Now()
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
	err = database.QueryRow(servertest.SQL(t, database,
		`SELECT COUNT(*) FROM {ratelimit_hits} WHERE bucket = ?`),
		hour.Key).Scan(&left)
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
	database, now := openDatabase(t), time.Now()
	_, err := database.Exec(servertest.SQL(t, database,
		`INSERT INTO {ratelimit_hits}
		(bucket, at, attempt) VALUES ('ip:192.0.2.1', ?, 'old')`),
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
	err = database.QueryRow(servertest.SQL(t, database,
		`SELECT COUNT(*) FROM {ratelimit_hits}`)).Scan(&left)
	if err != nil || left != 0 {
		t.Errorf("%d counts from before expires outlived the window "+
			"(%v)", left, err)
	}
}

// A window of zero would count nothing and let every request through.
func TestNewRefusesAWindowOfZero(t *testing.T) {
	if _, err := ratelimit.New(openDatabase(t), 0); err == nil {
		t.Error("New took a window of zero")
	}
}

// Part of a key can come from a visitor, so none may be too long or too
// strange to count, or share its count with another.
func TestAnyKeyHasItsOwnBudget(t *testing.T) {
	limiter, now := newLimiter(t), time.Now()
	long := "user:" + strings.Repeat("é", 1000)
	// What a server has in place of a key that is too long.
	asStored := fmt.Sprintf("sha256:%x", sha256.Sum256([]byte(long+"1")))
	for _, key := range []string{
		"user:ana", "user:Ana", "user:ana ", "user:aná", "", long + "1",
		long + "2", asStored, "user:\x00", "user:\xff", "user:\xfe",
	} {
		budget := ratelimit.Budget{Key: key, Limit: 1}
		if !take(t, limiter, now, budget) {
			t.Errorf("%.12q was refused by another key's count", key)
		}
		if take(t, limiter, now, budget) {
			t.Errorf("%.12q was not counted", key)
		}
	}
}

// Two requests that name the same budgets in different orders must not
// wait for each other for ever.
func TestBudgetsInAnyOrder(t *testing.T) {
	limiter, now := newLimiter(t), time.Now()
	var group sync.WaitGroup
	for round := range 40 {
		one := ratelimit.Budget{Key: "ip:192.0.2.1", Limit: 1000}
		two := ratelimit.Budget{Key: "team:1", Limit: 1000}
		if round%2 == 0 {
			one, two = two, one
		}
		group.Go(func() {
			ok, err := limiter.Take(context.Background(), now, one, two)
			if err != nil || !ok {
				t.Errorf("Take = %t, %v", ok, err)
			}
		})
	}
	group.Wait()
}

// Something on the table may stop the write, and then nothing was counted.
// An app on SQLite may have a driver of its own that does not count rows.
func TestSQLiteNeedsNoCount(t *testing.T) {
	commits := 0
	database := servertest.OpenUncounted(t, sql.ErrNoRows, func(query string) {
		if query == "COMMIT" {
			commits++
		}
	})
	for _, each := range ratelimit.Schema.All() {
		if _, err := database.Exec(each.SQL); err != nil {
			t.Fatal(err)
		}
	}
	limiter, err := ratelimit.New(database, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []bool{true, false} {
		allowed, err := limiter.Take(t.Context(), time.Now(),
			ratelimit.Budget{Key: "a", Limit: 1})
		if allowed != want || err != nil {
			t.Errorf("Take = %t, %v, want %t", allowed, err, want)
		}
	}
	if commits != 1 {
		t.Errorf("%d commits, want 1: nothing was written the second time",
			commits)
	}
}

func TestARequestThatIsNotCountedIsNotAllowed(t *testing.T) {
	database := openDatabase(t)
	if servertest.Server() != dialect.Postgres {
		t.Skip("only a Postgres trigger can drop a write")
	}
	limiter, err := ratelimit.New(database, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	_, err = database.Exec(`CREATE FUNCTION keep() RETURNS trigger
		LANGUAGE plpgsql AS $$ BEGIN RETURN NULL; END $$;
		CREATE TRIGGER keep BEFORE INSERT ON rastrillo_ratelimit_hits
		FOR EACH ROW EXECUTE FUNCTION keep()`)
	if err != nil {
		t.Fatal(err)
	}
	allowed, err := limiter.Take(t.Context(), time.Now(),
		ratelimit.Budget{Key: "a", Limit: 1})
	if allowed || err == nil {
		t.Errorf("Take = %t, %v, want an error", allowed, err)
	}
}

// A request that was cancelled as its attempt was saved is not let through
// on SQLite: whoever made it has gone.
func TestSQLiteTurnsAwayWhoLeftDuringTheCommit(t *testing.T) {
	var end context.CancelFunc
	database := servertest.OpenLate(t, "COMMIT", &end)
	_, err := migrate.Apply(t.Context(), migrate.Pool(database),
		ratelimit.Schema)
	if err != nil {
		t.Fatal(err)
	}
	limiter, err := ratelimit.New(database, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	budget := ratelimit.Budget{Key: "ip:192.0.2.1", Limit: 1}
	ctx, cancel := context.WithCancel(t.Context())
	end = cancel
	allowed, err := limiter.Take(ctx, time.Now(), budget)
	if allowed || !errors.Is(err, context.Canceled) {
		t.Errorf("allowed = %t, %v, want that it was cancelled", allowed, err)
	}
	if take(t, limiter, time.Now(), budget) {
		t.Error("the attempt that was saved does not count")
	}
}

// SQLite can begin a transaction and say that it was cancelled. Left open,
// it would be in the way of all that write next.
func TestACancelledStartLeavesNoTransaction(t *testing.T) {
	var end context.CancelFunc
	database := servertest.OpenLate(t, "BEGIN", &end)
	_, err := migrate.Apply(t.Context(), migrate.Pool(database),
		ratelimit.Schema)
	if err != nil {
		t.Fatal(err)
	}
	limiter, err := ratelimit.New(database, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	budget := ratelimit.Budget{Key: "ip:192.0.2.1", Limit: 1}
	ctx, cancel := context.WithCancel(t.Context())
	end = cancel
	_, err = limiter.Take(ctx, time.Now(), budget)
	if !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v, want that it was cancelled", err)
	}
	if !take(t, limiter, time.Now(), budget) {
		t.Error("the one that was cancelled counts")
	}
}
