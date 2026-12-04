package signin

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"strings"
	"time"

	"amadan.net/rastrillo/rastrillo/internal/sqllimit"
)

// The budgets for the two secret ways in, from the design's
// constraints. A passphrase guess counts against its account's five;
// a code's account budget is totp's, which slows a guesser rather than
// pausing the account. The client budget, for both, stops one client
// spreading its guesses over many accounts.
const (
	accountMisses = 5
	clientMisses  = 30
	missWindow    = 15 * time.Minute
)

// bucket is one budget a miss counts against.
type bucket = sqllimit.Bucket

// accountBucket is the budget the guesses at one account share, the
// passphrase's here and a code's in totp: its subject's, so every
// address that signs in as it draws on the same budget, else, for an
// address that is nobody's, the address's however it was typed. Any
// subject counts, enrolled or not: were only holders of the secret
// pooled, how a pause fell across two addresses would say who had
// one. Hashed so the table holds neither, and an unknown
// address has a budget like any other, or its answer would differ.
func accountBucket(subject, address string) bucket {
	kind, name := "subject:", subject
	if subject == "" {
		kind, name = "account:", strings.ToLower(strings.TrimSpace(address))
	}
	sum := sha256.Sum256([]byte(name))
	return bucket{Key: kind + hex.EncodeToString(sum[:]),
		Limit: accountMisses}
}

func clientBucket(ip string) bucket {
	return bucket{Key: "ip:" + ip, Limit: clientMisses}
}

// limiter counts misses in SQL, so a restart or a second process
// shares them.
type limiter struct {
	database *sql.DB
}

// reservation names the rows one attempt wrote, kept as its misses if
// the secret is wrong and deleted if it is right.
type reservation = sqllimit.Reservation

func (limit limiter) table() sqllimit.Table {
	return sqllimit.Table{DB: limit.database, Name: "signin_failures",
		Window: missWindow}
}

// reserve counts the attempt against every bucket before its secret is
// checked. paused true means a bucket was spent and nothing was written.
func (limit limiter) reserve(
	ctx context.Context, now time.Time, buckets []bucket,
) (held reservation, paused bool, err error) {
	return limit.table().Reserve(ctx, now, buckets)
}

// release gives a successful attempt its budget back: only misses are
// counted, so a person who signs in is not paused by their own
// sign-ins.
func (limit limiter) release(ctx context.Context, held reservation) error {
	return limit.table().Release(ctx, held)
}

// sweep is called from the app's sweep loop.
func (limit limiter) sweep(ctx context.Context, now time.Time) error {
	return limit.table().Sweep(ctx, now)
}
