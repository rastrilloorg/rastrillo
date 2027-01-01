# 🤖 ratelimit

`amadan.net/rastrillo/rastrillo/ratelimit`

A budget for a form anyone can post to: how many requests one visitor,
or one target such as a team, may make in a window. Without one, a
single script can fill a queue that is meant for everyone.
[`pow`](/docs/reference/pow) does not stop that on its own. Proof of
work makes each post cost something, but it does not limit how many
posts there are.

The counts are kept in SQL, so a restart or a second process shares
them. `signin` counts its sign-in misses with the same code.

## Wiring it up

Add `ratelimit.Schema` to the app's `BootSchema`. Build one `Limiter`
for each window you need, and sweep from the loop that sweeps `pow`:

```go
var BootSchema = migrate.Merge(apitoken.Schema, pow.Schema,
	ratelimit.Schema, Schema)

limits, err := ratelimit.New(writer, time.Hour)
if err != nil {
	return err
}
group.Loop(ctx, 10*time.Minute, func() {
	if err := limits.Sweep(ctx, time.Now()); err != nil {
		logger.Warn("sweep rate limits", "err", err)
	}
})
```

`New` refuses a window of zero, which would count nothing.

Every `Limiter` keeps its counts in one table, and each count records
when its own window ends. `Sweep` deletes the counts whose window has
ended, whichever limiter made them, so sweeping any one limiter is
enough, and an hourly sweep leaves a daily budget whole.

## Take

```go
type Budget struct {
	Key   string
	Limit int
}

func (limiter *Limiter) Take(
	ctx context.Context, now time.Time, budgets ...Budget,
) (bool, error)
```

`Take` counts one request against every budget and returns true. If any
budget is spent, it counts nothing and returns false. It runs in one
transaction, so requests sent in parallel cannot all get in under the
limit.

Give a public form two budgets: one for the visitor, keyed by their
address, and one for the target the form writes to. Start each key with
what it counts, such as `ip:` or `team:`, so two budgets never share a
count.

```go
// hops is the TrustedProxyHops setting the app gives auth.Config.
visitor := clientip.From(request, clientip.Hops(hops))
allowed, err := limits.Take(ctx, time.Now(),
	ratelimit.Budget{Key: "ip:" + visitor, Limit: 5},
	ratelimit.Budget{Key: "team:" + strconv.FormatInt(team, 10),
		Limit: 100})
if err != nil {
	return err
}
if !allowed {
	return op.Conflict{Message: "Too many requests. Try again later."}
}
```

Take the budgets before the write, and refuse where the visitor can see
it. Never answer "sent" for a request you did not keep.

Use the same hop count as sign-in, through
[`clientip.Hops`](/docs/reference/clientip#hops). Behind a proxy with no
hop count set, every visitor has the proxy's address and shares one
budget.

The target's budget limits how fast requests arrive. To limit how many can wait at once on SQLite, count and insert in one statement, so two requests cannot both see room for one:

```sql
INSERT INTO requests (team_id, address, created_at)
SELECT ?, ?, ?
WHERE (SELECT COUNT(*) FROM requests
       WHERE team_id = ? AND answered_at IS NULL) < 100
```

When no row is inserted, the queue is full: refuse that too. On MySQL and Postgres one statement isn't enough. Count and insert inside [`Exclusive`](/docs/reference/db#db-exclusive), with a name made from the team's id.

## Sweep

```go
func (limiter *Limiter) Sweep(ctx context.Context, now time.Time) error
```

`Sweep` deletes every count whose own window has ended, whichever
limiter made it, since they share a table. Those counts no longer
count, so keeping them only grows the table. It never deletes a count
that a longer window still holds.

## Declarations

```go
var Schema *migrate.Set

func New(database *sql.DB, window time.Duration) (*Limiter, error)
```

`Schema` creates `ratelimit_hits`, or `rastrillo_ratelimit_hits` on MySQL and Postgres. It is declared personal data, because
a key can hold a visitor's address, and it is kept only for the window.
