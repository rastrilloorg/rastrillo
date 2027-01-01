package ratelimit_test

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"amadan.net/rastrillo/rastrillo/dialect"
	"amadan.net/rastrillo/rastrillo/internal/servertest"
	"amadan.net/rastrillo/rastrillo/ratelimit"
)

// A client that has spent its budget can go on asking. Each of those
// requests would hold one of the pool's few connections while it waited.
func TestASpentBudgetTakesNoLock(t *testing.T) {
	if servertest.Server() == dialect.SQLite {
		t.Skip("SQLite has one writer")
	}
	database, now := openDatabase(t), time.Now()
	limiter, err := ratelimit.New(database, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	client := ratelimit.Budget{Key: "ip:192.0.2.1", Limit: 1}
	long := ratelimit.Budget{Key: strings.Repeat("a", 500), Limit: 1}
	team := ratelimit.Budget{Key: "team:1", Limit: 9}
	take(t, limiter, now, client, team)
	take(t, limiter, now, long)
	conn, err := database.Conn(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	tx, err := conn.BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	_, err = tx.Exec(`UPDATE rastrillo_locks SET id = id`)
	if err != nil {
		t.Fatal(err)
	}
	for _, spent := range []ratelimit.Budget{client, long} {
		ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
		allowed, err := limiter.Take(ctx, now, team, spent)
		cancel()
		if allowed || err != nil {
			t.Errorf("Take(%.10s) = %t, %v, want a refusal at once",
				spent.Key, allowed, err)
		}
	}
}

// Anyone can fill the table of a public form. A sweep in one piece would
// hold its lock for as long as that took to clear.
func TestASweepIsDoneInParts(t *testing.T) {
	if servertest.Server() == dialect.SQLite {
		t.Skip("SQLite sweeps with one statement")
	}
	database, now := openDatabase(t), time.Now()
	limiter, err := ratelimit.New(database, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	stamp := func(at time.Time) string {
		return at.UTC().Format("2006-01-02T15:04:05.000000000Z")
	}
	var rows []string
	var values []any
	for number := range 1700 {
		rows = append(rows, "(?, ?, 'old', ?)")
		ended := now.Add(time.Duration(number-1800) * time.Second)
		values = append(values, fmt.Sprint("ip:", number),
			stamp(ended.Add(-time.Hour)), stamp(ended))
	}
	_, err = database.Exec(servertest.SQL(t, database,
		`INSERT INTO {ratelimit_hits} (bucket, at, attempt, expires)
		VALUES `+strings.Join(rows, ", ")), values...)
	if err != nil {
		t.Fatal(err)
	}
	left := func() (left int) {
		err := database.QueryRow(
			`SELECT COUNT(*) FROM rastrillo_ratelimit_hits`).Scan(&left)
		if err != nil {
			t.Fatal(err)
		}
		return left
	}
	allow := servertest.RefuseDelete(t, database,
		"rastrillo_ratelimit_hits", "bucket = 'ip:1699'")
	if err := limiter.Sweep(t.Context(), now); err == nil {
		t.Fatal("the last count could be deleted")
	}
	if left := left(); left > 1000 {
		t.Errorf("%d counts are left, want what came first deleted", left)
	}
	allow()
	if err := limiter.Sweep(t.Context(), now); err != nil {
		t.Fatal(err)
	}
	if left := left(); left != 0 {
		t.Errorf("%d counts are left, want none", left)
	}
}
