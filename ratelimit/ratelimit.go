// Package ratelimit gives a form anyone can post to a budget per client
// and per target, so one client cannot spend what the form offers
// everyone. It counts in SQL with the code signin counts its misses
// with, so a restart or a second process shares the counts.
// docs/site/reference/ratelimit.md has the whole story.
package ratelimit

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"amadan.net/rastrillo/rastrillo/dialect"
	"amadan.net/rastrillo/rastrillo/internal/sqllimit"
)

// Budget is how many requests Key may make within the Limiter's window.
// Prefix the key with what it counts, "ip:" or "team:", so two budgets
// never share one by accident.
type Budget struct {
	Key   string
	Limit int
}

// Limiter counts requests against budgets over one window.
type Limiter struct {
	table sqllimit.Table
}

// New builds a Limiter on the database Schema was applied to.
func New(database *sql.DB, window time.Duration) (*Limiter, error) {
	switch {
	case database == nil:
		return nil, errors.New("rastrillo/ratelimit: pass the database " +
			"ratelimit.Schema was applied to")
	case window <= 0:
		// A window of zero counts nothing, so every request would pass.
		return nil, errors.New("rastrillo/ratelimit: the window must be " +
			"longer than zero, such as time.Hour")
	}
	if _, err := dialect.Of(database); err != nil {
		return nil, fmt.Errorf("rastrillo/ratelimit: %w", err)
	}
	return &Limiter{table: sqllimit.Table{DB: database,
		Name: "ratelimit_hits", Window: window, Expires: true}}, nil
}

// Take counts one request against every budget and reports true, or,
// when any budget is spent, counts nothing and reports false. It runs
// in one transaction, so requests racing in parallel each see the
// others and only the budget's worth get through.
func (limiter *Limiter) Take(
	ctx context.Context, now time.Time, budgets ...Budget,
) (bool, error) {
	buckets := make([]sqllimit.Bucket, len(budgets))
	for index, budget := range budgets {
		buckets[index] = sqllimit.Bucket(budget)
	}
	_, paused, err := limiter.table.Reserve(ctx, now, buckets)
	return err == nil && !paused, err
}

// Sweep deletes the counts whose own window has ended, every limiter's,
// since they share one table, and never a count a longer window still
// holds. Call it from the app's sweep loop, or the table grows with
// every request. Any one limiter will do.
func (limiter *Limiter) Sweep(ctx context.Context, now time.Time) error {
	return limiter.table.Sweep(ctx, now)
}
