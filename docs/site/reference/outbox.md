# outbox

`amadan.net/rastrillo/rastrillo/outbox`

Sends things that must leave the app, such as mail, once and durably.
A row is written with the change that needs it, and a drain delivers
it later.

## Schema

```go
var Schema *migrate.Set
```

Merge `Schema` into your boot set. It adds one table,
`rastrillo_outbox`, and an index of the rows still waiting to be sent.
Each row is one delivery: a `kind`, a `key` that is unique within its
kind, an optional `owner`, the `payload`, and its state: `queued`,
`sending`, `sent`, `failed`, `held` or `cancelled`. Times are Unix
seconds.

The table is marked as personal data. Its `owner` column identifies
whose rows erasure should delete. Erasure itself is not built yet. The
table is not exported, and changes to it are not audited, because the
change that enqueued a row is.

## Boxes and kinds

```go
func New(database *db.DB, cfg Config) (*Box, error)
func Register[T any](box *Box, kind Kind[T]) *Queue[T]
```

`New` opens a `Box` over the app's database. It returns an error naming
`rastrillo_outbox` if the table is missing, which means `Schema` was not
merged into the boot set. `Config` has `Now` (a clock, default
`time.Now`), `Logger` (default `slog.Default()`) and `Background`, the
`background.Group` that will run the drain.

`Register` declares one kind of delivery and returns the `Queue` that
enqueues it. It panics on an empty, duplicate or malformed `Name`
(lower case letters, digits, `_` and `-`, starting with a letter, 64
bytes at most) and on a nil `Send`, since those are mistakes in the
program.

A `Kind[T]` has these fields. Zero values take the defaults.

| Field | Meaning | Default |
| --- | --- | --- |
| `Name` | the kind's name in the table | required |
| `Send` | delivers one `Item[T]`; nil return means sent | required |
| `Uncertain` | a `Policy`, `Hold` or `Resend`, for when the outcome is unknown | `Hold` |
| `Backoff` | waits before each retry, built with `Waits` | 1m, 5m, 30m, 2h, 8h |
| `MaxAttempts` | sends before failing, or `Forever` | waits plus one |
| `Timeout` | limit for one `Send` | 1 minute |

An `Item[T]` carries `ID`, `Key`, `Owner`, `Attempt` (1 on the first
send) and the decoded `Payload`.

## Enqueueing

```go
func (q *Queue[T]) Enqueue(tx *gorm.DB, key string, payload T,
    options ...Option) (created bool, err error)
func (b *Box) Transaction(ctx context.Context,
    fn func(tx *gorm.DB) error) error
```

`Enqueue` writes a queued row through `tx`, so it commits or rolls back
with the rest of your change. `key` is unique within the kind and at
most 200 bytes. Enqueueing a key that already exists changes nothing
and returns `created == false`, so it is safe to retry a whole
operation. The payload is stored as JSON.

Two options adjust it. `Owner(subject)` records who the delivery is
about, so a future erasure of that person can delete the row. `At(t)`
delays the first send until `t`; it may be at most `carlos.MaxAhead`
from now.

`Box.Transaction` runs `fn` in a transaction and, after it commits,
tells the drain there may be work, and signals `Changed` if it
enqueued. Enqueue through the `tx` it gives you.

```go
func (q *Queue[T]) EnqueueTx(ctx context.Context, tx *sql.Tx, key string, payload T, options ...Option) (created bool, err error)
```

`EnqueueTx` is `Enqueue` for an app that does not use GORM. The transaction can come from any pool on the same database, including one your app opened itself. Call `Kick` after it commits, or the row waits for the next pass, up to a minute.

If `EnqueueTx` returns an error, do nothing more in that transaction and roll it back. If `dialect.Retryable(err)` is true, run the whole transaction again.

If the MySQL pool is your own, set `readTimeout` in its address. Without it, a server that stops answering can keep the call waiting, whatever `ctx` says.

## Draining

```go
func (b *Box) Drain(ctx context.Context) error
```

`Drain` runs one pass and returns when it is done, so a test can call it
and then look at the table. A pass:

1. Settles rows left `sending` whose lease has expired, because nobody
   knows whether they went. A `Hold` kind's row becomes `held`; a
   `Resend` kind's row is queued at its next backoff step, or `failed`
   if it has used `MaxAttempts`. Its `last_error` reads
   `outcome unknown: lease expired`. A row of a kind this box did not
   register becomes `held` without being sent, and its `last_error`
   says the kind has no handler here. Rows this process is still
   sending are left alone.
2. Claims the oldest due row that no other transaction has locked. No other pass can then claim it, in this process or another. The claim counts an attempt and leases the row for the kind's `Timeout` plus 30 seconds.
3. Calls `Send` for that row, outside any transaction and under a
   context that ends after `Timeout`, then records the result in its own
   write. It claims again until nothing is due.

Claiming one row at a time means a row is leased only while it is being
sent, so rows waiting behind slow sends never see their lease run out.
A lease prevents two passes from claiming the same row at once. If a
send outlasts its lease, another pass can claim the row while the first
send is still running. A pass sends each row at most
once, even one that is due again at once.

If several machines share the database, keep their clocks within five seconds of each other. Each one uses its own clock to decide that a lease has expired, so one that's ahead can send an item again while the first send is still going.

A pass only claims kinds registered on its `Box`. Rows of any other kind
stay `queued`, untouched, and the pass logs each such kind once per
process. A payload that no longer decodes into the kind's type is
`failed` without calling `Send`, with `last_error`
`<kind>: payload does not decode: <reason>`. A panic in `Send` is
recovered, logged with its stack, and treated as `Uncertain`.

`Send`'s context ends with `ctx`. If `ctx` ends during a pass, the
result of the send in progress is still recorded, and the pass claims
nothing more. The same goes for stopping `Config.Background`.

## Running the drain

```go
func (b *Box) Start(ctx context.Context) error
func (b *Box) Kick()
func (b *Box) NextDue() time.Time
func (b *Box) Changed() <-chan struct{}
```

Call `Start` once at boot, after migrations. It returns an error if
`Config.Background` is nil or already stopped, or if it was already
called. It first settles sends whose lease expired, as a pass does.
Then it starts one pass on `Config.Background` and returns without
waiting for it, so slow sends never hold back your app's start. That
pass delivers whatever was due while the app was down or asleep, and
stopping the group waits for it like any other pass. After that, passes
run on `Config.Background`:

- after a kick. `Box.Transaction` kicks after every commit, and `Kick`
  never waits. Passes run one at a time; a kick during a pass runs one
  more pass after it. A kick before `Start` does nothing, because
  `Start`'s pass covers it.
- when the next row can be sent, on a timer that each pass sets again.
  For a paused kind, that is no sooner than the end of the pause.
- every minute, in case a kick was missed, such as an `Enqueue` in a
  plain `db.Transaction`. This pass also deletes up to 500 `sent` or
  `cancelled` rows whose `finished_at` is 30 days old or more. `failed`
  and `held` rows stay until someone acts on them.

Passes end when `ctx` ends or the group stops. `background.Group.Stop`
waits for the send in progress and its result; the rest stay `queued`
for the next start. None of these passes is a request, so none of them
keeps an instance awake.

`NextDue` is when the box next has work: the earliest time a `queued`
row can be sent, or the `lease_until` of a `sending` row, counting only
kinds registered on the box. A `queued` row of a paused kind counts from
the end of the pause, and a pause with nothing queued does not count.
It is zero when there is none, and in the past when work is due now. If
the table cannot be read, it logs the error and returns the current
time, so a caller wakes too early rather than too late.

`Changed` receives when `NextDue` may have moved: after a commit through
`Box.Transaction` that enqueued, after each claim, and after a pass that
moved it. When wired to the platform, the signal can prompt a wake
update before the send ends, so a crash during a long send can still
leave a wake behind. It holds one signal at most, and nothing waits for
it to be read.

## What Send returns

```go
func Permanent(err error) error
func Uncertain(err error) error
func RetryAfter(wait time.Duration, err error) error
func Pause(wait time.Duration, err error) error
func Skip(reason string) error
```

Each wraps `err`, so `errors.Is` still finds it, and works when wrapped
again with `%w`; the outermost one decides.

| Return | Outcome |
| --- | --- |
| `nil` | `sent` |
| any other error | `queued` at the next backoff step, or `failed` once `MaxAttempts` sends are used |
| `Permanent(err)` | `failed` now |
| `Uncertain(err)` | the kind's policy: `Hold` makes it `held`, `Resend` treats it as any other error |
| `RetryAfter(d, err)` | `queued`, due after `d`; never `failed` |
| `Pause(d, err)` | `queued` at the next backoff step, never `failed`, and no row of this kind is claimed for `d` |
| `Skip(reason)` | `cancelled`, with `reason` as `last_error` |

Backoff uses the kind's waits in turn: the first failure waits the first
wait, and so on, and past the last wait it repeats the last. With
`MaxAttempts: Forever` a row is never failed by retries. `RetryAfter`
and `Pause` count as attempts but never fail a row: a rate limit says
nothing about the item. A pause lives in this process's
memory, so after a restart the next send meets the limit and pauses
again.

`last_error` keeps the error's text, cut to 1000 bytes. `sent`,
`failed`, `held` and `cancelled` set `finished_at`, and every result
clears the lease.

## Mail

```go
type Message struct{ To, Subject, Body string }

func Mail(box *Box, sender mail.Sender) *Queue[Message]
```

`Mail` registers the kind `mail` with the default policy (`Hold`, the
default waits) and sends each `Message` through `sender`. It maps the
transports' errors, found with `errors.As` and `errors.Is` through any
wrapping:

| Error | Outcome |
| --- | --- |
| `mail.CodeRate` | `RetryAfter` a minute |
| `mail.CodeCapReached`, `mail.CodePaused`, `mail.CodeMailerUnavailable` | `Pause` 15 minutes |
| `mail.CodeRejected`, `mail.CodeFromNotAllowed`, `mail.CodeBadRequest` | `Permanent` |
| `mail.ErrUnconfirmed`, `mail.ErrMaybeSent` | `Uncertain`, so `held` |
| any other `SubmitError` or error | returned as is: retried with backoff |

A sender that only logs (the `Logged` fallback) still accepts the
message and logs it, so development works without a mail transport.

## Seeing and acting on work

```go
func (b *Box) Operations(
    authorize func(context.Context, rastrillo.Actor) error,
) []op.Descriptor
```

`Operations` returns three operations, built with `op.Define`, for the
app to pass to `api.Operations` and `mcp.New` beside its own. People and
agents can then see held and failed work and act on it through the JSON
API and MCP.

Each one calls `authorize` with the caller first and returns its error
unchanged, so return an `op.Forbidden` to refuse. The outbox holds
personal data from every user and does not decide who is an operator,
so `authorize` is required: `Operations(nil)` panics. `op.Check` runs
before `authorize`, as for every operation, so the app's own policy
must also let the caller through. The default policy refuses tokens on
these operations, because they are not scoped to one person.

| Operation | Route | Does |
| --- | --- | --- |
| `outbox.list` | `GET /api/v1/outbox/list` | lists items, 50 to a page |
| `outbox.retry` | `POST /api/v1/outbox/retry` | sends a `held` or `failed` item once more, now |
| `outbox.cancel` | `POST /api/v1/outbox/cancel` | cancels a `queued`, `held` or `failed` item |

The MCP tools are `outbox_list`, `outbox_retry` and `outbox_cancel`.

`outbox.list` takes optional `state`, `kind` and `after` in the query
string. It lists `held` and `failed` items first, then the rest, newest
first within each group. It answers a `Page`: `items`, and `next_after`,
which you pass as `after` to get the next page, or null on the last
page. A `state` that is not one of the six, or an `after` that the list
did not hand out, is a 422. Each `Entry` has `id`, `kind`, `key`,
`owner`, `state`, `attempts`, `due_at`, `last_error`, `created_at`,
`finished_at` (null until the item finishes) and `handled`, which is
false for a kind this process did not register. The payload is never
returned.

`outbox.retry` and `outbox.cancel` take `{"id": …}` and answer a
`Status`, the item's `id` and new `state`. An unknown id is a 404.

`outbox.retry` claims the item under a lease, as a drain pass does, so a
pass or another retry cannot claim it while the lease holds. As with a
pass, a send that outlasts its lease can overlap a later claim. It calls
`Send` once, now, under the kind's `Timeout`, and answers when that is
done. A success makes the item `sent`, and `Skip` makes it `cancelled`.
Any other result ends it at once, without another backoff run: `held`
for `Uncertain`, whatever the kind's policy, and `failed` for everything
else. A person retrying something that has used its attempts is asking
for one more try, not five more hours of them. If the app stops during
the retry, the item becomes `held` once its lease runs out, for the same
reason. Its `due_at` stays as it was, and `attempts` keeps counting, so
the row shows the lifetime total. Retrying an item in any other state is
a 409 with `only held or failed items can be retried`, and so is
retrying a kind this process did not register.

`outbox.cancel` makes a `queued`, `held` or `failed` item `cancelled`
and sets `finished_at`, so the minute pass deletes it after 30 days. An
item already `cancelled` is answered as it is. An item being sent, or
already sent, is a 409.

After either one changes an item, `Changed` receives if `NextDue` moved.
